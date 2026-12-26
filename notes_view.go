package main

import (
	"cmp"
	"fmt"
	"slices"
	"strings"

	caution "github.com/nullentropy/caution"

	"switchboard/driver"
	"switchboard/platform"
	"switchboard/repo"
)

func onSide(l repo.DiffLine, side string) (int, bool) {
	switch {
	case side == "new" && (l.Kind == '+' || l.Kind == ' '):
		return l.New, true
	case side == "old" && (l.Kind == '-' || l.Kind == ' '):
		return l.Old, true
	}
	return 0, false
}

func changeSpots(fd repo.FileDiff, notes []placedNote) []noteSpot {
	var out []noteSpot
	for _, n := range notes {
		if n.Path != fd.Path {
			continue
		}
		sp := noteSpot{id: n.ID, text: n.Text, side: n.Side, from: -1}
		for i, l := range fd.Lines {
			if no, ok := onSide(l, n.Side); ok && no >= n.at && no <= n.last {
				if sp.from < 0 {
					sp.from = i
				}
				sp.after = i
			}
		}
		if sp.from >= 0 {
			out = append(out, sp)
		}
	}
	return out
}

func samePath(abs, rel string) bool {
	return abs == rel || strings.HasSuffix(abs, "/"+rel)
}

func inlineSpots(ds []repo.FileDiff, notes []placedNote) ([]repo.DiffLine, []noteSpot, bool) {
	var lines []repo.DiffLine
	var spots []noteSpot
	more := false
	for _, d := range ds {
		if len(ds) > 1 {
			lines = append(lines, repo.DiffLine{Kind: '@', Text: driver.ShortPath(d.Path)})
		}
		for _, n := range notes {
			if !samePath(d.Path, n.Path) {
				continue
			}
			if sp, ok := matchNote(d.Lines, n); ok {
				sp.from += len(lines)
				sp.after += len(lines)
				spots = append(spots, sp)
			}
		}
		lines = append(lines, d.Lines...)
		more = more || d.More > 0
	}
	if len(lines) > repo.InlineDiffMax {
		lines, more = lines[:repo.InlineDiffMax], true
	}
	kept := spots[:0]
	for _, sp := range spots {
		if sp.after < len(lines) {
			kept = append(kept, sp)
		}
	}
	return lines, kept, more
}

func squash(s string) string { return strings.Join(strings.Fields(s), " ") }

func matchNote(lines []repo.DiffLine, n placedNote) (noteSpot, bool) {
	changed := byte('+')
	if n.Side == "old" {
		changed = '-'
	}
	want := n.Changed
	if len(want) == 0 {
		for k := range n.Lines {
			want = append(want, k)
		}
	}
	lo, hi := want[0], want[len(want)-1]
	core := make([]string, 0, hi-lo+1)
	for _, s := range n.Lines[lo : hi+1] {
		core = append(core, squash(repo.ClipBytes(s, repo.ChangeLimits.LineBytes)))
	}
	var run []int
	try := func() (noteSpot, bool) {
		for i := 0; i+len(core) <= len(run); i++ {
			ok := true
			for k, s := range core {
				l := lines[run[i+k]]
				if squash(l.Text) != s || slices.Contains(want, lo+k) && l.Kind != changed {
					ok = false
					break
				}
			}
			if ok {
				return noteSpot{id: n.ID, text: n.Text, side: n.Side, from: run[i], after: run[i+len(core)-1]}, true
			}
		}
		return noteSpot{}, false
	}
	for i, l := range lines {
		if l.Kind == '@' {
			if sp, ok := try(); ok {
				return sp, true
			}
			run = run[:0]
			continue
		}
		if _, ok := onSide(l, n.Side); ok {
			run = append(run, i)
		}
	}
	return try()
}

func (a *Agent) SetNotesHidden(on bool) {
	a.mu.Lock()
	a.Meta.NotesHidden = on
	a.mu.Unlock()
	a.hub.save()
	a.hub.each(func(v *View) { v.s.Update(func() { v.changesReady(a) }) })
}

func (p *changesPane) toggleNotes() {
	a := p.f.a
	a.SetNotesHidden(!a.meta().NotesHidden)
	p.c, p.have = p.f.v.hub.changesOf(a)
	p.render()
}

func (p *changesPane) drawNotesButton() {
	n := len(p.c.notes)
	hidden := p.f.a.meta().NotesHidden
	var order []noteRef
	if n > 0 || hidden {
		order = p.noteOrder()
	}
	if sig := fmt.Sprintf("%d\x00%t\x00%d", n, hidden, len(order)); sig != p.notesSig {
		p.notesSig = sig
		p.notesBtn.Clear()
		p.notePos = nil
		w := 0.0
		if n > 0 || hidden {
			label := "Hide notes"
			if hidden {
				label = fmt.Sprintf("Show notes (%d)", n)
			}
			row := caution.HStack().Gap(6).Align("center").Anchor(fill())
			if len(order) > 0 {
				atW := textW(fmt.Sprintf("Note %d of %d", len(order), len(order)), 12, false) + 8
				p.notePos = caution.Label("").FontSize(12).Color("$inkDim").Anchor(caution.A{CenterX: px(0), CenterY: px(0)})
				row.Kids(
					arrowButton("↑", "Previous note ("+platform.ShiftLabel+"N)", func() { p.nextNote(-1) }),
					caution.Panel().Width(atW).Height(28).Kids(p.notePos),
					arrowButton("↓", "Next note (N)", func() { p.nextNote(1) }),
					caution.Panel().Width(4),
				)
				w += 28 + atW + 28 + 4 + 4*6
			}
			btnW := textW(label, 13, false) + 28
			row.Add(caution.Panel().Width(btnW).Height(28).Kids(
				caution.Button(label).Tip("Notes the agent wrote on why it changed these lines").OnClick(p.toggleNotes).Anchor(fill())))
			w += btnW
			p.notesBtn.Add(row)
		}
		p.notesBtn.Width(w)
		p.titles.Anchor(caution.A{Left: px(58), Right: px(w + 110), CenterY: px(0)})
	}
	if p.notePos != nil {
		at := noteCount(len(order))
		if i := p.noteAt(order); i >= 0 {
			at = fmt.Sprintf("Note %d of %d", i+1, len(order))
		}
		p.notePos.SetText(at)
	}
}

func noteCount(n int) string {
	if n == 1 {
		return "1 note"
	}
	return fmt.Sprintf("%d notes", n)
}

func noteBadgeW(n int) float64 {
	if n == 0 {
		return 0
	}
	return textW(fmt.Sprint(n), 11, false) + 28
}

func (p *changesPane) noteBadge(path string, n int) *caution.PanelNode {
	if n == 0 {
		return caution.Panel().Width(0)
	}
	bg, ink, tip := "$accent", "$bg", noteCount(n)+" from the agent. Click to go to the first."
	if p.f.a.meta().NotesHidden {
		bg, ink, tip = "$control", "$inkFaint", noteCount(n)+" from the agent, hidden"
	}
	return caution.Panel().Width(noteBadgeW(n)).Height(18).Radius(9).Bg(bg).Kids(
		caution.HStack().Gap(4).Align("center").Anchor(caution.A{CenterX: px(0), CenterY: px(0)}).Kids(
			icon(icNote, 11, ink),
			caution.Label(fmt.Sprint(n)).FontSize(11).Weight(700).Color(ink)),
		caution.Glass().HoverFill("$hover").Anchor(fill()).Tip(tip).OnPick(func(_, _ float64, _ caution.Node) { p.firstNote(path) }))
}

func (p *changesPane) spots(fd repo.FileDiff) []noteSpot {
	if p.f.a.meta().NotesHidden {
		return nil
	}
	return changeSpots(fd, p.c.notes)
}

func (f *focusView) inlineNotes(ds []repo.FileDiff) []placedNote {
	if len(ds) == 0 {
		return nil
	}
	if f.a.meta().NotesHidden {
		return nil
	}
	c, ok := f.v.hub.changesOf(f.a)
	if !ok {
		return nil
	}
	return c.notes
}

func (f *focusView) refreshInline() {
	es := f.a.Snapshot().Entries
	for i := range f.shown {
		sh := &f.shown[i]
		if sh.stat != nil && i < len(es) && len(es[i].Diff) > 0 {
			f.showStat(sh, es[i])
		}
		if sh.open && sh.isDiff && i < len(es) {
			f.refreshDiff(sh, es[i])
		}
	}
}

const icNote = "\ue117"

func noteSpans(n int) []caution.Span {
	if n == 0 {
		return nil
	}
	return []caution.Span{{Text: "  "}, {Text: icNote, Font: "Lucide", Color: "$accent"}, {Text: fmt.Sprintf(" %d", n), Color: "$accent"}}
}

func noteSpansW(n int, size float64) float64 {
	if n == 0 {
		return 0
	}
	return textW("  ", size, false) + size + textW(fmt.Sprintf(" %d", n), size, false)
}

func notesIn(notes []placedNote, path string) int {
	n := 0
	for _, p := range notes {
		if p.Path == path {
			n++
		}
	}
	return n
}

func (f *focusView) editNoteCount(ds []repo.FileDiff) int {
	if len(ds) == 0 || f.a == f.v.hub.Dispatcher {
		return 0
	}
	c, ok := f.v.hub.changesOf(f.a)
	if !ok {
		return 0
	}
	_, spots, _ := inlineSpots(ds, c.notes)
	return len(spots)
}

func (v *View) nextNote(dir int) {
	if v.focus != nil && v.focus.chg != nil && v.focus.chg.isOpen() {
		v.focus.chg.nextNote(dir)
	}
}

type noteRef struct{ path, id string }

func (p *changesPane) noteOrder() []noteRef {
	var out []noteRef
	for _, fd := range p.c.files {
		spots := p.spots(fd)
		slices.SortStableFunc(spots, func(a, b noteSpot) int { return cmp.Compare(a.after, b.after) })
		for _, sp := range spots {
			out = append(out, noteRef{fd.Path, sp.id})
		}
	}
	return out
}

func (p *changesPane) noteAt(order []noteRef) int {
	return slices.Index(order, noteRef{p.sel, p.dv.focus})
}

func (p *changesPane) nextNote(dir int) {
	order := p.noteOrder()
	if len(order) == 0 {
		return
	}
	i := p.noteAt(order)
	if i >= 0 {
		p.goToNote(order[(i+dir+len(order))%len(order)])
		return
	}
	here := p.find(p.sel)
	next := slices.IndexFunc(order, func(r noteRef) bool { return p.find(r.path) >= here })
	if next < 0 {
		next = len(order)
	}
	if dir < 0 {
		next += len(order) - 1
	}
	p.goToNote(order[next%len(order)])
}

func (p *changesPane) firstNote(path string) {
	order := p.noteOrder()
	i := slices.IndexFunc(order, func(r noteRef) bool { return r.path == path })
	if i < 0 {
		p.pick(path)
		return
	}
	p.goToNote(order[i])
}

func (p *changesPane) goToNote(r noteRef) {
	if r.path != p.sel {
		p.pick(r.path)
		if row := p.rows[r.path]; row != nil {
			row.Reveal()
		}
	}
	p.dv.reveal(r.id)
	p.drawNotesButton()
}
