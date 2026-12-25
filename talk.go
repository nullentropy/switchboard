package main

import (
	"errors"
	"fmt"
	"path"
	"slices"
	"strings"
	"switchboard/repo"
)

var talkRoles = []string{"Explain", "Critique", "Ask"}

var talkAsks = map[string]string{
	"Explain":  "Explain this change to the user: what it does, how it fits the code around it, and why it was likely made this way. Keep it short and concrete.",
	"Critique": "Review this change critically. Look for bugs, missed cases, and simpler or safer ways to do it. Say plainly what is wrong and what you would do instead, or say that nothing is wrong.",
	"Ask":      "Answer the user's question about this change.",
}

func (h *Hub) StartTalk(orig *Agent, role, text, file string, lines []repo.DiffLine) (*Agent, error) {
	ask, ok := talkAsks[role]
	if !ok {
		return nil, fmt.Errorf("unknown role %q", role)
	}
	text = strings.TrimSpace(text)
	if role == "Ask" && text == "" {
		return nil, errors.New("write the question to ask")
	}
	o := orig.Snapshot()
	about := &About{Session: o.Meta.ID, Role: role, Path: file}
	about.New, about.Old = spans(lines)
	about.Rows, about.Pos = talkRows(lines), addedPos(lines)
	if c, ok := h.changesOf(orig); ok {
		if fd, ok := c.find([]string{file}, "new"); ok {
			if from, to, ok := locateTalk(about, fd.Lines); ok {
				about.Pos = addedPos(fd.Lines[from : to+1])
			}
		}
	}
	a, err := h.New(Meta{Provider: o.Meta.Provider, Title: role + " · " + path.Base(file), Cwd: o.Meta.Cwd, Host: o.Meta.Host, Account: o.Meta.Account,
		Mode: "plan", Goal: o.Meta.Goal, About: about}, false)
	if err != nil {
		return nil, err
	}
	a.Send(talkPrompt(ask, text, o, about, lines))
	return a, nil
}

func spans(lines []repo.DiffLine) (newSpan, oldSpan [2]int) {
	grow := func(sp *[2]int, n int) {
		if n <= 0 {
			return
		}
		if sp[0] == 0 || n < sp[0] {
			sp[0] = n
		}
		sp[1] = max(sp[1], n)
	}
	for _, only := range []bool{true, false} {
		for _, l := range lines {
			if only && l.Kind != '+' && l.Kind != '-' {
				continue
			}
			if l.Kind != '-' {
				grow(&newSpan, l.New)
			}
			if l.Kind != '+' {
				grow(&oldSpan, l.Old)
			}
		}
		if newSpan[0] > 0 || oldSpan[0] > 0 {
			return newSpan, oldSpan
		}
	}
	return newSpan, oldSpan
}

func rowFilter(changedOnly bool) func(repo.DiffLine) bool {
	return func(l repo.DiffLine) bool {
		return l.Kind == '+' || l.Kind == '-' || !changedOnly && l.Kind == ' '
	}
}

func addedPos(lines []repo.DiffLine) int {
	for _, l := range lines {
		if l.Kind == '+' {
			return l.New
		}
	}
	return 0
}

func talkRows(lines []repo.DiffLine) []string {
	keep := rowFilter(slices.ContainsFunc(lines, rowFilter(true)))
	var rows []string
	for _, l := range lines {
		if keep(l) {
			rows = append(rows, string(l.Kind)+l.Text)
		}
	}
	return rows
}

func talkMatches(a *About, lines []repo.DiffLine) [][2]int {
	if len(a.Rows) == 0 {
		return nil
	}
	keep := rowFilter(slices.ContainsFunc(a.Rows, func(r string) bool { return r[0] == '+' || r[0] == '-' }))
	var idx []int
	for i, l := range lines {
		if keep(l) {
			idx = append(idx, i)
		}
	}
	var out [][2]int
	for i := 0; i+len(a.Rows) <= len(idx); i++ {
		ok := true
		for k, r := range a.Rows {
			l := lines[idx[i+k]]
			if l.Kind != r[0] || squash(l.Text) != squash(r[1:]) {
				ok = false
				break
			}
		}
		if ok {
			out = append(out, [2]int{idx[i], idx[i+len(a.Rows)-1]})
		}
	}
	return out
}

func locateTalk(a *About, lines []repo.DiffLine) (int, int, bool) {
	ms := talkMatches(a, lines)
	if len(ms) == 0 {
		return 0, 0, false
	}
	best := ms[0]
	for _, m := range ms[1:] {
		if dist(addedPos(lines[m[0]:m[1]+1]), a.Pos) < dist(addedPos(lines[best[0]:best[1]+1]), a.Pos) {
			best = m
		}
	}
	return best[0], best[1], true
}

func shiftLine(p int, changed []repo.DiffLine) int {
	if !slices.ContainsFunc(changed, func(l repo.DiffLine) bool { return l.Old > 0 || l.New > 0 }) {
		return p
	}
	delta := 0
	for _, l := range changed {
		switch {
		case l.Kind == '-' && l.Old == p:
			return 0
		case l.Kind == '-' && l.Old < p:
			delta--
		case l.Kind == '+' && l.New <= p+delta:
			delta++
		}
	}
	return p + delta
}

func aboutSpan(a *About) string {
	sp := a.New
	if sp[0] == 0 {
		sp = a.Old
	}
	switch {
	case sp[0] == 0:
		return ""
	case sp[0] == sp[1]:
		return fmt.Sprintf(" line %d", sp[0])
	}
	return fmt.Sprintf(" lines %d-%d", sp[0], sp[1])
}

func talkPrompt(ask, text string, o Snapshot, about *About, lines []repo.DiffLine) string {
	var b strings.Builder
	b.WriteString(ask + "\n\n")
	if text != "" {
		fmt.Fprintf(&b, "The user says: %s\n\n", text)
	}
	fmt.Fprintf(&b, "The change is in %s%s, made by another session, %q, in this folder.\n", about.Path, aboutSpan(about), o.Meta.Title)
	if req := requestFor(o.Entries, about); req != "" {
		fmt.Fprintf(&b, "The user's request that led to it: %q\n", req)
	}
	var notes []string
	for _, n := range o.Meta.Notes {
		if _, ok := matchNote(lines, placedNote{Note: n}); samePath(about.Path, n.Path) && ok {
			notes = append(notes, "- "+n.Text)
		}
	}
	if len(notes) > 0 {
		b.WriteString("Notes that session left on these lines, on why it made them this way:\n" + strings.Join(notes, "\n") + "\n")
	}
	b.WriteString("\n```diff\n")
	for _, l := range lines {
		switch l.Kind {
		case '+', '-', ' ':
			b.WriteString(string(l.Kind) + l.Text + "\n")
		case '@':
			b.WriteString(l.Text + "\n")
		}
	}
	b.WriteString("```\n\nRead the code around the change as you need. Do not edit files: this conversation is read-only.")
	return b.String()
}

func mapThrough(es []Entry, k int, file string, p int) int {
	for _, later := range es[k+1:] {
		for _, d := range later.Diff {
			if p > 0 && samePath(d.Path, file) {
				p = shiftLine(p, d.Changed)
			}
		}
	}
	return p
}

func madeHere(a *About, es []Entry, k int, d repo.FileDiff) bool {
	for _, m := range talkMatches(a, d.Changed) {
		if mapThrough(es, k, a.Path, addedPos(d.Changed[m[0]:m[1]+1])) == a.Pos {
			return true
		}
	}
	return false
}

func requestFor(es []Entry, about *About) string {
	last, found := "", ""
	for k, e := range es {
		if e.Kind == EntryUser {
			last = e.Text
		}
		for _, d := range e.Diff {
			if samePath(d.Path, about.Path) && madeHere(about, es, k, d) {
				found = last
			}
		}
	}
	return found
}

func (h *Hub) agentByID(id string) *Agent {
	for _, a := range h.Agents() {
		if a.meta().ID == id {
			return a
		}
	}
	return nil
}

func (h *Hub) SendToOriginal(talk *Agent) error {
	s := talk.Snapshot()
	about := s.Meta.About
	if about == nil {
		return errors.New("this session is not about a change")
	}
	orig := h.agentByID(about.Session)
	if orig == nil {
		return errors.New("the session that made the change is gone")
	}
	reply := ""
	for _, e := range s.Entries {
		if e.Kind == EntryAssistant && strings.TrimSpace(e.Text) != "" {
			reply = e.Text
		}
	}
	if reply == "" {
		return errors.New("there is no reply to send yet")
	}
	orig.Send(fmt.Sprintf("From a %s conversation about your change to %s%s:\n\n%s", about.Role, about.Path, aboutSpan(about), reply))
	return nil
}

func talksOn(h *Hub, orig *Agent, file string, all []repo.DiffLine, lo, hi int) []*Agent {
	id := orig.meta().ID
	var out []*Agent
	for _, a := range h.Agents() {
		ab := a.meta().About
		if ab == nil || ab.Session != id || !samePath(file, ab.Path) && !samePath(ab.Path, file) {
			continue
		}
		if from, to, ok := locateTalk(ab, all); ok && from <= hi && to >= lo {
			out = append(out, a)
		}
	}
	return out
}

func talksOnEdit(h *Hub, orig *Agent, es []Entry, k int, d repo.FileDiff) []*Agent {
	id := orig.meta().ID
	var out []*Agent
	for _, a := range h.Agents() {
		ab := a.meta().About
		if ab != nil && ab.Session == id && (samePath(d.Path, ab.Path) || samePath(ab.Path, d.Path)) && madeHere(ab, es, k, d) {
			out = append(out, a)
		}
	}
	return out
}

func (h *Hub) settleTalks(orig *Agent, c changes) {
	if c.noGit || c.err != "" {
		return
	}
	id, moved := orig.meta().ID, false
	for _, t := range h.Agents() {
		ab := t.meta().About
		if ab == nil || ab.Session != id {
			continue
		}
		fd, ok := c.find([]string{ab.Path}, "new")
		if !ok {
			continue
		}
		from, to, ok := locateTalk(ab, fd.Lines)
		if !ok {
			continue
		}
		if pos := addedPos(fd.Lines[from : to+1]); pos != ab.Pos {
			next := *ab
			next.Pos = pos
			t.mu.Lock()
			t.Meta.About = &next
			t.mu.Unlock()
			moved = true
		}
	}
	if moved {
		h.save()
	}
}
