package main

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"

	caution "github.com/nullentropy/caution"

	"switchboard/host"
)

const finishTimeout = 2 * time.Minute

func (h *Hub) finishCLI(m Meta) string {
	if !h.Settings().Finish || m.Worktree == "" || m.WorkBranch == "" || m.Repo == "" || m.Cloud != nil || m.Review != nil {
		return ""
	}
	url, _ := metaOps(m).Git(m.Repo, nil, "remote", "get-url", "origin")
	cli := forgeCLI(url)
	if cli == "" {
		return "local"
	}
	if p, err := whichOn(m.Host, nil, cli); err != nil || p == "" {
		return ""
	}
	return cli
}

func forgeCLI(url string) string {
	switch {
	case strings.Contains(url, "github.com"):
		return "gh"
	case strings.Contains(url, "gitlab"):
		return "glab"
	}
	return ""
}

func (h *Hub) forge(m Meta, stdin string, argv ...string) (string, error) {
	ctx, cancel := context.WithTimeout(context.Background(), finishTimeout)
	defer cancel()
	r, err := hosts.get(m.Host).Run(ctx, host.Cmd{Argv: argv, Dir: worktreeTop(m), Stdin: []byte(stdin), Timeout: finishTimeout})
	if err != nil {
		return "", err
	}
	if r.Code != 0 {
		return string(r.Out), errors.New(cmp.Or(strings.TrimSpace(string(r.Err)), fmt.Sprintf("%s exited with status %d", argv[0], r.Code)))
	}
	return string(r.Out), nil
}

func baseBranch(m Meta) string {
	return strings.TrimPrefix(metaOps(m).UpstreamRef(m.Repo), "refs/remotes/origin/")
}

type prInfo struct {
	url, state string
	checks     []prCheck
	checksErr  string
}

type prCheck struct{ name, result string }

func (h *Hub) readPR(m Meta, cli string) (*prInfo, error) {
	b := m.WorkBranch
	if cli == "glab" {
		out, err := h.forge(m, "", "glab", "mr", "view", b, "--output", "json")
		if err != nil {
			if strings.Contains(err.Error(), "no open merge request") || strings.Contains(err.Error(), "not found") {
				return nil, nil
			}
			return nil, err
		}
		var v struct {
			URL   string `json:"web_url"`
			State string `json:"state"`
		}
		if err := json.Unmarshal([]byte(out), &v); err != nil {
			return nil, err
		}
		p := &prInfo{url: v.URL, state: v.State}
		if text, err := h.forge(m, "", "glab", "ci", "status", "--branch", b); err == nil {
			p.checksErr = strings.TrimSpace(text)
		} else {
			p.checksErr = err.Error()
		}
		return p, nil
	}
	out, err := h.forge(m, "", "gh", "pr", "view", b, "--json", "url,state")
	if err != nil {
		if strings.Contains(err.Error(), "no pull requests found") {
			return nil, nil
		}
		return nil, err
	}
	var v struct{ URL, State string }
	if err := json.Unmarshal([]byte(out), &v); err != nil {
		return nil, err
	}
	p := &prInfo{url: v.URL, state: strings.ToLower(v.State)}
	out, err = h.forge(m, "", "gh", "pr", "checks", b, "--json", "name,bucket")
	var list []struct{ Name, Bucket string }
	if json.Unmarshal([]byte(out), &list) == nil && len(list) > 0 {
		for _, c := range list {
			p.checks = append(p.checks, prCheck{c.Name, c.Bucket})
		}
	} else if err != nil {
		p.checksErr = err.Error()
	}
	return p, nil
}

func (h *Hub) openPR(m Meta, cli string, d prDraft) error {
	if err := pushBranch(m); err != nil {
		return err
	}
	base := baseBranch(m)
	if cli == "glab" {
		argv := []string{"glab", "mr", "create", "--source-branch", m.WorkBranch, "--title", d.title, "--description", d.body, "--yes"}
		if base != "" {
			argv = append(argv, "--target-branch", base)
		}
		_, err := h.forge(m, "", argv...)
		return err
	}
	argv := []string{"gh", "pr", "create", "--head", m.WorkBranch, "--title", d.title, "--body-file", "-"}
	if base != "" {
		argv = append(argv, "--base", base)
	}
	_, err := h.forge(m, d.body, argv...)
	return err
}

func pushBranch(m Meta) error {
	_, err := metaOps(m).Git(worktreeTop(m), []string{"GIT_TERMINAL_PROMPT=0"}, "push", "-u", "origin", m.WorkBranch)
	return err
}

type branchState struct {
	dirty []string
	ahead int
	base  string
}

func readBranch(m Meta, cli string) (branchState, error) {
	ops := metaOps(m)
	top := worktreeTop(m)
	var st branchState
	tracked, err := ops.Git(top, nil, "diff", "--name-only", "HEAD")
	if err != nil {
		return st, err
	}
	untracked, err := ops.Git(top, nil, "ls-files", "--others", "--exclude-standard")
	if err != nil {
		return st, err
	}
	st.dirty = slices.Compact(slices.Sorted(slices.Values(slices.DeleteFunc(slices.Concat(strings.Split(tracked, "\n"), strings.Split(untracked, "\n")), func(s string) bool { return s == "" }))))
	ref := "HEAD"
	st.base = "the branch checked out in " + shortPathOn(m.Host, m.Repo)
	if cli != "local" {
		b := baseBranch(m)
		if b == "" {
			st.ahead = -1
			return st, nil
		}
		ref, st.base = "origin/"+b, "origin/"+b
	}
	n, err := ops.Git(m.Repo, nil, "rev-list", "--count", ref+".."+m.WorkBranch)
	if err != nil {
		return st, err
	}
	st.ahead, err = strconv.Atoi(n)
	return st, err
}

func commitWork(m Meta, msg string) error {
	ops := metaOps(m)
	top := worktreeTop(m)
	if b, _ := ops.Git(top, nil, "symbolic-ref", "--short", "HEAD"); b != m.WorkBranch {
		return errors.New("The worktree is on " + cmp.Or(b, "a detached HEAD") + ", not " + m.WorkBranch + ". Switch it back first")
	}
	if _, err := ops.Git(top, nil, "add", "-A"); err != nil {
		return err
	}
	_, err := ops.Git(top, nil, "commit", "-m", cmp.Or(strings.TrimSpace(msg), m.Title))
	return err
}

type finishStep int

const (
	stepEmpty finishStep = iota
	stepOpen
	stepCommit
	stepShow
	stepCommitPush
)

func nextStep(dirty, ahead int, prState string) finishStep {
	switch {
	case prState != "" && dirty > 0 && (prState == "open" || prState == "opened"):
		return stepCommitPush
	case prState != "":
		return stepShow
	case dirty > 0:
		return stepCommit
	case ahead == 0:
		return stepEmpty
	}
	return stepOpen
}

func (h *Hub) mergePR(m Meta, cli string) error {
	if cli == "glab" {
		_, err := h.forge(m, "", "glab", "mr", "merge", m.WorkBranch, "--squash", "--yes")
		return err
	}
	_, err := h.forge(m, "", "gh", "pr", "merge", m.WorkBranch, "--squash")
	return err
}

func (h *Hub) mergeLocal(m Meta, msg string) error {
	ops := metaOps(m)
	if st, err := ops.Git(m.Repo, nil, "status", "--porcelain", "--untracked-files=no"); err != nil {
		return err
	} else if st != "" {
		return errors.New(shortPathOn(m.Host, m.Repo) + " has uncommitted changes. Commit or stash them first")
	}
	if left, err := worktreeLeftovers(m); err == nil && strings.Contains(left, "uncommitted") {
		return errors.New("The worktree has uncommitted changes. Commit them first")
	}
	if c, err := mergeConflicts(m); err != nil {
		return err
	} else if len(c) > 0 {
		return errors.New("Merging would conflict in " + nameSome(c, 5) + ". Rebase the branch first")
	}
	if _, err := ops.Git(m.Repo, nil, "merge", "--squash", m.WorkBranch); err != nil {
		_, _ = ops.Git(m.Repo, nil, "reset", "--merge")
		return err
	}
	if _, err := ops.Git(m.Repo, nil, "commit", "--no-edit", "-m", cmp.Or(strings.TrimSpace(msg), m.Title)); err != nil {
		_, _ = ops.Git(m.Repo, nil, "reset", "--merge")
		return err
	}
	return nil
}

var finishLabels = map[string]string{"gh": "Pull request", "glab": "Merge request", "local": "Merge"}

func (v *View) finishMenu(a *Agent) []caution.ContextItem {
	m := a.meta()
	switch cli := v.hub.finishCLI(m); cli {
	case "":
		return nil
	case "local":
		return []caution.ContextItem{{Title: "Squash merge into " + shortPathOn(m.Host, m.Repo) + "…", OnPick: func() { v.openPRDialog(a, cli) }}}
	default:
		return []caution.ContextItem{{Title: finishLabels[cli] + "…", OnPick: func() { v.openPRDialog(a, cli) }}}
	}
}

func (f *focusView) loadFinish() {
	if f.v.s == nil || f.archived || f.a == f.v.hub.Dispatcher {
		return
	}
	m := f.a.meta()
	go func() {
		cli := f.v.hub.finishCLI(m)
		f.v.s.Update(func() { f.showFinish(cli) })
	}()
}

func (f *focusView) showFinish(cli string) {
	if f.v.focus != f || cli == f.finishCLI {
		return
	}
	f.finishCLI = cli
	f.finish.Clear()
	label := finishLabels[cli]
	if label == "" {
		f.finish.Width(0)
		f.fitHead()
		return
	}
	glyph, tip := icSend, "Open a "+strings.ToLower(label)+" for "+f.a.meta().WorkBranch
	if cli == "local" {
		glyph, tip = icLayers, "Squash merge this session's branch into "+shortPathOn(f.a.meta().Host, f.a.meta().Repo)
	}
	f.finish.Width(labelW(label, 12, 550)+37).Kids(
		caution.HStack().Gap(6).Align("center").Anchor(caution.A{Left: px(9), CenterY: px(0)}).Kids(
			icon(glyph, 13, "$inkDim"),
			caution.Label(label).FontSize(12).Weight(550).Color("$inkDim"),
		),
		caution.Glass().HoverFill("$hover").Anchor(fill()).Tip(tip).
			OnPick(func(_, _ float64, _ caution.Node) { f.v.openPRDialog(f.a, cli) }),
	)
	f.fitHead()
}

var finishNouns = map[string]string{"gh": "pull request", "glab": "merge request", "local": "squash merge"}

func finishTitle(cli string) string {
	n := finishNouns[cli]
	return strings.ToUpper(n[:1]) + n[1:]
}

type prDialog struct {
	v       *View
	a       *Agent
	cli     string
	m       Meta
	d       *caution.DialogNode
	body    *caution.StackNode
	buttons *caution.StackNode
	lines   int
	extra   float64
	pr      *prInfo
	st      branchState
	step    finishStep
	job     *finishStatus
	dr      *prDraft
	use     prDraft
	drafted bool
}

func (v *View) finishChanged(a *Agent, s Status) {
	if p := v.prOpen; p != nil && p.a == a && v.dialog == p.d {
		p.sync()
		return
	}
	f := s.Finish
	if f == nil || f.Draft == nil || f.Err != "" || v.prSeen[a] == f.Draft {
		return
	}
	v.markSeen(a, f.Draft)
	if v.dialog == nil {
		v.openPRDialog(a, f.CLI)
	}
}

func (v *View) markSeen(a *Agent, d *prDraft) {
	if v.prSeen == nil {
		v.prSeen = map[*Agent]*prDraft{}
	}
	v.prSeen[a] = d
}

func (v *View) openPRDialog(a *Agent, cli string) {
	m := a.meta()
	body := caution.VStack().Gap(6).Align("stretch").Anchor(caution.A{Left: px(20), Right: px(20), Top: px(16)})
	buttons := caution.HStack().Gap(8).Anchor(caution.A{Right: px(20), Bottom: px(20)})
	p := &prDialog{v: v, a: a, cli: cli, m: m, body: body, buttons: buttons,
		d: caution.Dialog(finishTitle(cli)+" for "+m.WorkBranch).CardSize(640, 300).Kids(body, buttons)}
	v.prOpen = p
	v.showDialog(p.d)
	p.load()
}

func (p *prDialog) fit() {
	p.d.CardSize(640, max(180, 110+float64(p.lines)*20+p.extra))
}

func (p *prDialog) line(text, color string) {
	p.body.Add(caution.Label(text).FontSize(13).Color(color).Wrap())
	p.lines += 1 + len(text)/88
	p.fit()
}

func (p *prDialog) field(label string, n caution.Node, h float64) {
	p.body.Add(caution.Label(label).FontSize(12).Weight(550).Color("$inkDim"))
	p.body.Add(n)
	p.extra += 26 + h
	p.fit()
}

func (p *prDialog) reset() {
	p.lines, p.extra = 0, 0
	p.body.Clear()
	p.buttons.Clear()
}

func (p *prDialog) dismiss() {
	p.a.editFinish(nil, func(f *finishStatus) { f.Err = "" })
	p.v.closeDialog()
}

func (p *prDialog) showError(err error) {
	p.reset()
	p.line(err.Error(), "$stFail")
	p.buttons.Kids(caution.Button("Close").OnClick(p.dismiss), caution.Button("Try again").OnClick(p.load))
}

func (p *prDialog) act(label string, primary bool, fn func() error) *caution.ButtonNode {
	b := caution.Button(label)
	if primary {
		b.Primary()
	}
	return b.OnClick(func() {
		if p.dr != nil {
			p.use = *p.dr
		}
		p.drafted = false
		p.a.editFinish(nil, func(f *finishStatus) { f.Err = "" })
		p.reset()
		p.line(label+"…", "$inkDim")
		go func() {
			err := fn()
			if err != nil {
				p.a.finishFailed(p.cli, err)
			} else {
				p.a.clearFinish()
			}
			p.v.s.Update(func() {
				if p.v.dialog != p.d {
					return
				}
				if err != nil {
					p.showError(err)
					return
				}
				if p.cli != "local" {
					p.load()
					return
				}
				p.v.closeDialog()
				p.v.hub.refreshChanges(p.a)
			})
		}()
	})
}

func (p *prDialog) sync() {
	if !p.drafted {
		return
	}
	f := p.a.Status().Finish
	if f != nil && f.Draft != nil {
		p.v.markSeen(p.a, f.Draft)
	}
	if f == nil && p.job == nil || f != nil && p.job != nil && f.Rev == p.job.Rev {
		return
	}
	if f == nil || p.job == nil || f.Draft != p.job.Draft {
		p.dr = nil
		if f != nil && f.Draft != nil {
			c := *f.Draft
			p.dr = &c
		}
	}
	p.job = f
	p.render()
}

func (p *prDialog) ask() {
	p.v.hub.prepareDraft(p.a, p.cli, p.step, p.st.base)
	p.sync()
}

func (p *prDialog) render() {
	p.reset()
	p.buttons.Add(caution.Button("Close").OnClick(p.dismiss))
	if p.pr != nil {
		p.showPR()
	}
	switch p.step {
	case stepEmpty:
		what := map[bool]string{true: "merge", false: "open a " + finishNouns[p.cli] + " for"}[p.cli == "local"]
		p.line(p.m.WorkBranch+" has no commits ahead of "+p.st.base+" and no uncommitted changes, so there is nothing to "+what+".", "$inkDim")
	case stepOpen, stepCommit, stepCommitPush:
		p.showWork()
	}
	if p.pr != nil {
		p.prButtons()
	}
}

func (p *prDialog) showPR() {
	pr := p.pr
	p.line(pr.url, "$ink")
	p.line("State: "+pr.state, "$inkDim")
	if pr.state == "merged" {
		p.line("Once the session finishes, Clean up can remove it with its worktree and branch.", "$inkDim")
	}
	if len(pr.checks) == 0 && pr.checksErr != "" {
		p.line(clip(pr.checksErr, 400), "$inkDim")
	}
	for _, c := range pr.checks {
		color := map[string]string{"pass": "$stReady", "fail": "$stFail", "cancel": "$stFail", "pending": "$stNeed"}[c.result]
		p.line(c.name+": "+c.result, cmp.Or(color, "$inkDim"))
	}
}

func (p *prDialog) showWork() {
	m, dirty := p.m, p.st.dirty
	switch {
	case len(dirty) > 0:
		p.line(plural(len(dirty), "uncommitted change")+" in the worktree:", "$ink")
		for _, f := range dirty[:min(len(dirty), 8)] {
			p.line(f, "$inkDim")
		}
		if len(dirty) > 8 {
			p.line(fmt.Sprintf("and %d more", len(dirty)-8), "$inkDim")
		}
	case p.cli == "local":
		p.line("Commits every change on "+m.WorkBranch+" as one commit on the branch checked out in "+shortPathOn(m.Host, m.Repo)+".", "$inkDim")
	default:
		p.line(m.WorkBranch+" has no open "+finishNouns[p.cli]+". Opening one pushes the branch.", "$inkDim")
	}
	if p.job != nil && p.job.Err != "" {
		p.line(p.job.Err, "$stFail")
	}
	switch {
	case p.dr == nil && (p.job == nil || !p.job.Busy):
		p.buttons.Add(caution.Button("Ask again").OnClick(p.ask))
	case p.dr == nil && p.job.Sent:
		p.line("Asking the session to write the texts. If it asks for permission, answer it in the session.", "$inkDim")
	case p.dr == nil:
		p.line("The session is in a turn. Switchboard asks it to write the texts when the turn ends.", "$inkDim")
	default:
		p.showDraft()
	}
}

func (p *prDialog) showDraft() {
	h, a, m, cli, step, dirty := p.v.hub, p.a, p.m, p.cli, p.step, p.st.dirty
	needs := draftNeeds(cli, step)
	if slices.Contains(needs, "commit") {
		p.field("Commit message", caution.TextArea(p.dr.commit).Rows(3).OnInput(func(s string) { p.dr.commit = s }), 66)
	}
	if slices.Contains(needs, "title") {
		p.field(finishTitle(cli)+" title", caution.TextField(p.dr.title).OnInput(func(s string) { p.dr.title = s }), 30)
	}
	if slices.Contains(needs, "body") {
		p.field("Description", caution.TextArea(p.dr.body).Rows(10).OnInput(func(s string) { p.dr.body = s }), 200)
	}
	label := map[string]string{"gh": "Open pull request", "glab": "Open merge request", "local": "Squash merge"}[cli]
	then := func() error {
		if cli == "local" {
			return h.mergeLocal(m, p.use.commit)
		}
		return h.openPR(m, cli, prDraft{title: strings.TrimSpace(p.use.title), body: p.use.body})
	}
	if step == stepCommitPush {
		label, then = "Push", func() error { return pushBranch(m) }
	}
	if step != stepOpen {
		label = "Commit and " + strings.ToLower(label[:1]) + label[1:]
	}
	p.buttons.Add(caution.Button("Ask again").OnClick(p.ask))
	p.buttons.Add(p.act(label, true, func() error {
		name := map[string]string{"local": "merge"}[cli]
		if step == stepCommitPush {
			name = "push"
		} else if name == "" {
			name = "open-pr"
		}
		if step != stepOpen {
			if err := h.scripts.finishCheck(a, "commit", dirty); err != nil {
				return err
			}
		}
		if err := h.scripts.finishCheck(a, name, dirty); err != nil {
			return err
		}
		if step != stepOpen {
			if err := commitWork(m, p.use.commit); err != nil {
				return err
			}
		}
		return then()
	}))
}

func (p *prDialog) prButtons() {
	pr, dirty := p.pr, p.st.dirty
	p.buttons.Add(caution.Button("Open in browser").OnClick(func() { p.v.openWeb(pr.url) }))
	p.buttons.Add(caution.Button("Refresh").OnClick(p.load))
	if pr.state == "open" || pr.state == "opened" {
		p.buttons.Add(p.act("Squash and merge", p.step != stepCommitPush, func() error {
			if err := p.v.hub.scripts.finishCheck(p.a, "merge", dirty); err != nil {
				return err
			}
			return p.v.hub.mergePR(p.m, p.cli)
		}))
	}
}

func (p *prDialog) load() {
	p.drafted = false
	p.reset()
	p.line("Reading "+p.m.WorkBranch+"…", "$inkDim")
	go func() {
		var pr *prInfo
		var err error
		if p.cli != "local" {
			pr, err = p.v.hub.readPR(p.m, p.cli)
		}
		b, berr := readBranch(p.m, p.cli)
		err = cmp.Or(err, berr)
		if err != nil {
			p.a.finishFailed(p.cli, err)
		}
		p.v.s.Update(func() {
			if p.v.dialog != p.d {
				return
			}
			if err != nil {
				p.showError(err)
				return
			}
			p.loaded(pr, b)
		})
	}()
}

func (p *prDialog) loaded(pr *prInfo, b branchState) {
	p.pr, p.st = pr, b
	state := ""
	if pr != nil {
		state = pr.state
	}
	p.step = nextStep(len(b.dirty), b.ahead, state)
	if p.step == stepEmpty || p.step == stepShow {
		p.a.clearFinish()
		p.render()
		return
	}
	p.drafted, p.job, p.dr = true, nil, nil
	f := p.a.Status().Finish
	if f != nil && f.CLI == p.cli && (f.Draft != nil && f.Draft.has(draftNeeds(p.cli, p.step)) || f.Busy && f.Step == p.step) {
		p.sync()
		return
	}
	p.ask()
}
