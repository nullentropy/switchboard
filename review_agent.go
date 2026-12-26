package main

import (
	"cmp"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"switchboard/repo"
)

const (
	draftTool     = "draft_comment"
	draftToolFull = toolsNotePrefix + draftTool
	commentMax    = 2000
	contextCap    = 150_000
)

const reviewPrompt = "You help the user review a change in Switchboard's review view. The user reads the diff there and asks you about it. " +
	"A message may start with [switchboard] sections that give the change as it stands and the lines the user selected; the latest copy of the change is the current one. " +
	"You can read files. You cannot change them or run commands. Answer from the change and the code around it, and name the file and line you mean. " +
	"When the user asks for review comments, add each one with the " + draftTool + " tool. It lands in the review as a draft the user keeps, edits or deletes; nothing reaches the change's author until the user sends or posts it."

var draftToolDef = map[string]any{
	"name": draftTool,
	"description": "Draft a review comment on lines of the change under review. It shows in the review as your draft, which the user keeps, edits or deletes. " +
		"Nothing reaches the change's author until the user sends or posts it. Draft comments only when the user asks for them.",
	"annotations": map[string]any{"readOnlyHint": true},
	"inputSchema": obj(map[string]any{
		"path":    strProp("The file as the review lists it, relative to the repository root."),
		"side":    map[string]any{"type": "string", "enum": []string{"new", "old"}, "description": "new for lines as the change leaves them, old for removed lines. Leave out for new."},
		"start":   map[string]any{"type": "integer", "description": "First line of the range, from 1."},
		"end":     map[string]any{"type": "integer", "description": "Last line of the range. Leave out for one line."},
		"comment": strProp("The comment, written to the change's author."),
		"session": strProp("When several sessions in the review changed the file, the one the comment is for: its title or id. Leave out otherwise."),
	}, "path", "start", "comment"),
}

func (h *Hub) reviewAgentFor(r ReviewRef) (*Agent, error) {
	if a := h.reviewAgent(r); a != nil {
		return a, nil
	}
	if r.PR != nil {
		return nil, errors.New("this review's session was removed. Ask the dispatcher to open the pull request again")
	}
	ss := h.reviewSessions(r)
	if len(ss) == 0 {
		return nil, errors.New("there is nothing left to review")
	}
	m := ss[0].meta()
	account := ""
	if m.Provider == "" {
		account = m.Account
	}
	ref := r
	ref.Told = ""
	return h.New(Meta{Title: clip("Review · "+h.reviewTitle(r), 40), Cwd: m.Cwd, Host: m.Host, Account: account, Mode: "plan", Goal: m.Goal, Review: &ref}, false)
}

func (h *Hub) reviewDirs(a *Agent) []string {
	m := a.meta()
	if m.Review == nil {
		return nil
	}
	var out []string
	for _, s := range h.reviewSessions(*m.Review) {
		if sm := s.meta(); sm.Host == m.Host && sm.Cwd != m.Cwd && !slices.Contains(out, sm.Cwd) {
			out = append(out, sm.Cwd)
		}
	}
	return out
}

type reviewSel struct {
	who, path string
	lines     []repo.DiffLine
}

func shortHash(s string) string {
	sum := sha256.Sum256([]byte(s))
	return hex.EncodeToString(sum[:8])
}

func (h *Hub) AskReview(r ReviewRef, text string, sel *reviewSel) (*Agent, error) {
	text = strings.TrimSpace(text)
	if text == "" {
		return nil, errors.New("write a question first")
	}
	a, err := h.reviewAgentFor(r)
	if err != nil {
		return nil, err
	}
	if h.isArchived(a) {
		return nil, errors.New("the review's agent is archived. Restore it to send it a message")
	}
	var notes []string
	if d, ok := h.reviewOf(r); ok {
		ctx := reviewContext(r, d)
		if sum := shortHash(ctx); a.meta().Review.Told != sum {
			notes = append(notes, ctx)
			a.mu.Lock()
			next := *a.Meta.Review
			next.Told = sum
			a.Meta.Review = &next
			a.mu.Unlock()
		}
	}
	if sel != nil && len(sel.lines) > 0 {
		notes = append(notes, selectionNote(*sel))
	}
	if len(notes) > 0 {
		a.mu.Lock()
		if a.note != "" {
			notes = append([]string{a.note}, notes...)
		}
		a.note = strings.Join(notes, "\n\n")
		a.mu.Unlock()
	}
	a.Send(text)
	h.save()
	return a, nil
}

func diffLineText(l repo.DiffLine) string {
	switch l.Kind {
	case '@', '\\':
		return l.Text
	}
	return string(l.Kind) + l.Text
}

func diffText(fd repo.FileDiff) string {
	var b strings.Builder
	old := cmp.Or(fd.OldPath, fd.Path)
	fmt.Fprintf(&b, "--- a/%s\n+++ b/%s\n", old, fd.Path)
	switch {
	case fd.Binary:
		b.WriteString("(binary file)\n")
	case fd.TooLarge:
		b.WriteString("(too large to include here; read the file)\n")
	}
	for _, l := range fd.Lines {
		b.WriteString(diffLineText(l) + "\n")
	}
	if fd.More > 0 {
		fmt.Fprintf(&b, "(%d more lines not included; read the file)\n", fd.More)
	}
	return b.String()
}

func groupWhat(g reviewGroup) string {
	if g.worktree {
		return "Its change is its branch and uncommitted edits against the merge base with its base branch."
	}
	return "Its change is everything in its folder since it started."
}

func reviewContext(r ReviewRef, d reviewData) string {
	var b strings.Builder
	b.WriteString("[switchboard] The change under review.\n")
	if r.PR != nil && len(d.groups) > 0 && d.groups[0].a != nil {
		m := d.groups[0].a.meta()
		pr := m.Review.PR
		fmt.Fprintf(&b, "\nPull request %s#%d, %q by %s, from %s into %s: %s\nIts head is checked out at %s.\n", pr.Repo, pr.Number, pr.Title, pr.Author, pr.Head, pr.Base, pr.URL, m.Cwd)
		if p := d.pr; p != nil {
			if body := strings.TrimSpace(p.body); body != "" {
				b.WriteString("\nDescription:\n" + body + "\n")
			}
			if len(p.talk) > 0 {
				b.WriteString("\nConversation:\n")
				for _, t := range p.talk {
					who := t.who
					if t.verdict != "" {
						who += " (" + t.verdict + ")"
					}
					fmt.Fprintf(&b, "%s: %s\n", who, strings.TrimSpace(t.text))
				}
			}
			if ts := append(append([]prThread(nil), p.threads...), p.stale...); len(ts) > 0 {
				b.WriteString("\nReview threads:\n")
				for _, t := range ts {
					at := fmt.Sprintf("%s, %s line %d", t.path, t.side, t.line)
					if t.line == 0 {
						at = t.path + ", on an older version"
					}
					b.WriteString(at + ":\n")
					for _, p := range t.posts {
						fmt.Fprintf(&b, "  %s: %s\n", p.who, strings.TrimSpace(p.text))
					}
				}
			}
		}
	}
	for _, g := range d.groups {
		if g.a == nil {
			continue
		}
		if !g.pr {
			m := g.a.meta()
			fmt.Fprintf(&b, "\nSession %q (id %s), in %s. %s\n", m.Title, m.ID[:min(8, len(m.ID))], m.Cwd, groupWhat(g))
		}
		switch {
		case g.c.err != "":
			b.WriteString("Its changes could not be read: " + g.c.err + "\n")
			continue
		case len(g.c.files) == 0:
			b.WriteString("It has no changes.\n")
			continue
		}
		b.WriteString("```diff\n")
		for _, fd := range g.c.files {
			t := diffText(fd)
			if b.Len()+len(t) > contextCap {
				fmt.Fprintf(&b, "(the rest of the diff is too long to include; %s and later files are not shown, read them)\n", fd.Path)
				break
			}
			b.WriteString(t)
		}
		b.WriteString("```\n")
	}
	return b.String()
}

func selectionNote(s reviewSel) string {
	where := s.path
	if s.who != "" {
		where += " in " + s.who + "'s change"
	}
	var b strings.Builder
	fmt.Fprintf(&b, "[switchboard] The user selected these lines of %s:\n```diff\n", where)
	for _, l := range s.lines {
		b.WriteString(diffLineText(l) + "\n")
	}
	b.WriteString("```")
	return b.String()
}

func matchesSession(a *Agent, who string) bool {
	m := a.meta()
	return strings.EqualFold(m.Title, who) || len(who) >= 4 && strings.HasPrefix(m.ID, who)
}

func (a *Agent) DraftComment(args map[string]any) (string, error) {
	if err := missingArgs([]map[string]any{draftToolDef}, draftTool, args); err != nil {
		return "", err
	}
	m := a.meta()
	if m.Review == nil {
		return "", errors.New("only a review's agent can draft review comments")
	}
	str := func(k string) string { s, _ := args[k].(string); return strings.TrimSpace(s) }
	path, side, who := strings.TrimPrefix(str("path"), "./"), cmp.Or(str("side"), "new"), str("session")
	if side != "new" && side != "old" {
		return "", fmt.Errorf("side is new or old, not %q", side)
	}
	start, end := intArg(args["start"]), intArg(args["end"])
	if start <= 0 {
		return "", errors.New("start is a line number from 1")
	}
	text := str("comment")
	if len(text) > commentMax {
		return "", fmt.Errorf("a comment is at most %d characters", commentMax)
	}
	r := *m.Review
	d, ok := a.hub.reviewOf(r)
	if !ok {
		d = a.hub.computeReview(r, false, reviewData{})
	}
	var hits []reviewGroup
	var fds []repo.FileDiff
	for _, g := range d.groups {
		if g.a == nil || who != "" && !g.pr && !matchesSession(g.a, who) {
			continue
		}
		for _, f := range g.c.files {
			if f.Path == path || strings.HasSuffix(path, "/"+f.Path) {
				hits, fds = append(hits, g), append(fds, f)
				break
			}
		}
	}
	switch len(hits) {
	case 0:
		return "", fmt.Errorf("%s is not in the change under review. Use the path as the review lists it", path)
	case 1:
	default:
		var names []string
		for _, g := range hits {
			names = append(names, fmt.Sprintf("%q", g.title))
		}
		return "", fmt.Errorf("%s changed %s. Give session to pick one", strings.Join(names, " and "), path)
	}
	g, fd := hits[0], fds[0]
	c := Comment{Path: fd.Path, Side: side, Start: start, Text: text, By: "agent"}
	if end > start {
		c.End = end
	}
	lines := fd.Lines
	if side == "new" && canWhole(fd) {
		if src, err := g.c.source(fd, "new"); err == nil {
			lines = wholeFile(fd.Lines, src)
		}
	}
	for _, l := range lines {
		if n, ok := onSide(l, side); ok && n >= start && n <= c.last() {
			c.Lines = append(c.Lines, l.Text)
		}
	}
	if len(c.Lines) == 0 {
		return "", fmt.Errorf("%s has no %s line %d in this change", fd.Path, side, start)
	}
	added := g.a.AddComment(c)
	return fmt.Sprintf("Drafted %s on %s, %s. The user keeps, edits or deletes it.", added.ID, fd.Path, commentWhere(c)), nil
}

func (a *Agent) demoReview() {
	a.demoSay(1200*time.Millisecond, "Read "+demoRedirectPath, Entry{Kind: EntryTool, Tool: "Read", Text: demoRedirectPath, Detail: "ok"})
	_, _ = a.DraftComment(map[string]any{"path": demoRedirectPath, "start": 7.0,
		"comment": "`/\\evil.example` still passes this check, and some browsers read it as `//evil.example`. Reject a `next` that starts with `/\\` too."})
	time.Sleep(1200 * time.Millisecond)
	a.demoDone("The fix closes the open redirect for `//evil.example`, because a link with a host fails the check. One gap: `/\\evil.example` parses as a plain path and passes, and some browsers follow it to another site. I drafted a comment on line 7 of `" + demoRedirectPath + "`.")
}
