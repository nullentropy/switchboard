package main

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	caution "github.com/nullentropy/caution"

	"switchboard/host"
)

const finishTimeout = 2 * time.Minute

func (h *Hub) finishCLI(m Meta) string {
	if !h.Settings().Finish || m.Worktree == "" || m.WorkBranch == "" || m.Repo == "" || m.Cloud != nil {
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

// nil with no error means the branch has no pull request yet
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
	// gh exits non-zero while checks are pending or failing, so read the output either way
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

func (h *Hub) openPR(a *Agent, cli string) error {
	s := a.Snapshot()
	m := s.Meta
	if _, err := metaOps(m).Git(worktreeTop(m), []string{"GIT_TERMINAL_PROMPT=0"}, "push", "-u", "origin", m.WorkBranch); err != nil {
		return err
	}
	body := prSummary(s, h.work(a))
	base := baseBranch(m)
	if cli == "glab" {
		argv := []string{"glab", "mr", "create", "--source-branch", m.WorkBranch, "--title", m.Title, "--description", body, "--yes"}
		if base != "" {
			argv = append(argv, "--target-branch", base)
		}
		_, err := h.forge(m, "", argv...)
		return err
	}
	argv := []string{"gh", "pr", "create", "--head", m.WorkBranch, "--title", m.Title, "--body-file", "-"}
	if base != "" {
		argv = append(argv, "--base", base)
	}
	_, err := h.forge(m, body, argv...)
	return err
}

func (h *Hub) mergePR(m Meta, cli string) error {
	if cli == "glab" {
		_, err := h.forge(m, "", "glab", "mr", "merge", m.WorkBranch, "--squash", "--yes")
		return err
	}
	_, err := h.forge(m, "", "gh", "pr", "merge", m.WorkBranch, "--squash")
	return err
}

func (h *Hub) mergeLocal(m Meta) error {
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
	if _, err := ops.Git(m.Repo, nil, "commit", "--no-edit", "-m", m.Title); err != nil {
		_, _ = ops.Git(m.Repo, nil, "reset", "--merge")
		return err
	}
	return nil
}

func (v *View) finishMenu(a *Agent) []caution.ContextItem {
	m := a.Snapshot().Meta
	switch v.hub.finishCLI(m) {
	case "":
		return nil
	case "local":
		return []caution.ContextItem{{Title: "Squash merge into " + shortPathOn(m.Host, m.Repo) + "…", OnPick: func() { v.confirmMergeLocal(a) }}}
	case "glab":
		return []caution.ContextItem{{Title: "Merge request…", OnPick: func() { v.openPRDialog(a, "glab") }}}
	}
	return []caution.ContextItem{{Title: "Pull request…", OnPick: func() { v.openPRDialog(a, "gh") }}}
}

func (v *View) confirmMergeLocal(a *Agent) {
	m := a.Snapshot().Meta
	errL := caution.Label("").FontSize(12).Color("$stFail").Wrap()
	busy := false
	merge := func() {
		if busy {
			return
		}
		busy = true
		errL.SetText("Merging…")
		go func() {
			err := v.hub.mergeLocal(m)
			v.s.Update(func() {
				busy = false
				if err != nil {
					errL.SetText(err.Error())
					return
				}
				v.closeDialog()
				v.hub.refreshChanges(a)
			})
		}()
	}
	v.showDialog(caution.Dialog("Squash merge "+m.WorkBranch+"?").CardSize(480, 200).Kids(
		caution.VStack().Gap(8).Align("stretch").Anchor(caution.A{Left: px(20), Right: px(20), Top: px(16)}).Kids(
			caution.Label("Commits every change on "+m.WorkBranch+" as one commit, \""+m.Title+"\", on the branch checked out in "+shortPathOn(m.Host, m.Repo)+".").
				FontSize(13).Color("$inkDim").Wrap(),
			errL,
		),
		caution.HStack().Gap(8).Anchor(caution.A{Right: px(20), Bottom: px(20)}).Kids(
			caution.Button("Cancel").OnClick(v.closeDialog),
			caution.Button("Squash merge").Primary().OnClick(merge),
		),
	))
}

func (v *View) openPRDialog(a *Agent, cli string) {
	m := a.Snapshot().Meta
	noun := map[string]string{"gh": "pull request", "glab": "merge request"}[cli]
	body := caution.VStack().Gap(6).Align("stretch").Anchor(caution.A{Left: px(20), Right: px(20), Top: px(16)})
	buttons := caution.HStack().Gap(8).Anchor(caution.A{Right: px(20), Bottom: px(20)})
	d := caution.Dialog(strings.ToUpper(noun[:1])+noun[1:]+" for "+m.WorkBranch).CardSize(520, 300).Kids(body, buttons)
	lines := 0
	line := func(text, color string) {
		body.Add(caution.Label(text).FontSize(13).Color(color).Wrap())
		lines += 1 + len(text)/70
		d.CardSize(520, max(180, 110+float64(lines)*20))
	}
	var load func()
	act := func(label string, primary bool, fn func() error) *caution.Node {
		b := caution.Button(label)
		if primary {
			b.Primary()
		}
		return b.OnClick(func() {
			body.Clear()
			buttons.Clear()
			line(label+"…", "$inkDim")
			go func() {
				err := fn()
				v.s.Update(func() {
					if err != nil {
						lines = 0
						body.Clear()
						line(err.Error(), "$stFail")
						buttons.Kids(caution.Button("Close").OnClick(v.closeDialog), caution.Button("Try again").OnClick(load))
						return
					}
					load()
				})
			}()
		})
	}
	load = func() {
		lines = 0
		body.Clear()
		buttons.Clear()
		line("Reading the "+noun+"…", "$inkDim")
		go func() {
			p, err := v.hub.readPR(m, cli)
			v.s.Update(func() {
				lines = 0
				body.Clear()
				buttons.Clear()
				buttons.Add(caution.Button("Close").OnClick(v.closeDialog))
				switch {
				case err != nil:
					line(err.Error(), "$stFail")
					buttons.Add(caution.Button("Try again").OnClick(load))
				case p == nil:
					line(m.WorkBranch+" has no open "+noun+". Opening one pushes the branch and uses the session's PR summary as its description.", "$inkDim")
					buttons.Add(act("Open "+noun, true, func() error { return v.hub.openPR(a, cli) }))
				default:
					line(p.url, "$ink")
					line("State: "+p.state, "$inkDim")
					if p.state == "merged" {
						line("Once the session finishes, Clean up can remove it with its worktree and branch.", "$inkDim")
					}
					if len(p.checks) == 0 && p.checksErr != "" {
						line(clip(p.checksErr, 400), "$inkDim")
					}
					for _, c := range p.checks {
						color := map[string]string{"pass": "$stReady", "fail": "$stFail", "cancel": "$stFail", "pending": "$stNeed"}[c.result]
						line(c.name+": "+c.result, cmp.Or(color, "$inkDim"))
					}
					buttons.Add(caution.Button("Open in browser").OnClick(func() { openURL(p.url) }))
					buttons.Add(caution.Button("Refresh").OnClick(load))
					if p.state == "open" || p.state == "opened" {
						buttons.Add(act("Squash and merge", true, func() error { return v.hub.mergePR(m, cli) }))
					}
				}
			})
		}()
	}
	v.showDialog(d)
	load()
}
