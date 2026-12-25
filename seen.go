package main

import (
	"fmt"
	"slices"
	"time"

	caution "github.com/nullentropy/caution"
)

func labelledOther(e Entry) bool {
	switch e.Kind {
	case EntryAssistant, EntryError:
		return true
	case EntryUser:
		return e.From == "dispatcher" || e.From == "switchboard" || e.From == "parent"
	}
	return false
}

func newSince(es []Entry, seen time.Time) int {
	if seen.IsZero() {
		return -1
	}
	for i, e := range es {
		if labelledOther(e) && e.At.After(seen) {
			return i
		}
	}
	return -1
}

func markUnseen(box *caution.StackNode, on bool) {
	if on == (box.NumKids() > 0) {
		return
	}
	box.Clear()
	if on {
		box.Kids(caution.Panel().Width(7), caution.Panel().Width(7).Height(7).Radius(3.5).Bg("$accent").Tip("New messages since you last looked"))
	}
}

func (v *View) showSeen(a *Agent) {
	s := a.Status()
	if t := v.tiles[a]; t != nil {
		t.snap.Meta.Seen, t.snap.Unseen = s.Meta.Seen, s.Unseen
		t.showUnseen(t.snap)
	}
	if r := v.rows[a]; r != nil && v.focus != nil {
		r.showAgent(v, a, s)
	}
}

func newestAt(es []Entry) time.Time {
	var t time.Time
	for _, e := range es {
		if e.At.After(t) {
			t = e.At
		}
	}
	return t
}

func sentLabel(at, now time.Time) string {
	if at.IsZero() {
		return ""
	}
	at = at.In(now.Location())
	y, m, d := at.Date()
	ny, nm, nd := now.Date()
	switch {
	case y == ny && m == nm && d == nd:
		return at.Format("15:04") + " · " + sinceLabel(now.Sub(at))
	case y == ny:
		return at.Format("Mon 2 Jan 15:04")
	}
	return at.Format("Mon 2 Jan 2006 15:04")
}

func sinceLabel(d time.Duration) string {
	switch {
	case d < time.Minute:
		return "just now"
	case d < time.Hour:
		return fmt.Sprintf("%d min ago", int(d.Minutes()))
	case d < 2*time.Hour:
		return "1 hour ago"
	}
	return fmt.Sprintf("%d hours ago", int(d.Hours()))
}

func (a *Agent) markSeen(t time.Time) bool {
	a.mu.Lock()
	defer a.mu.Unlock()
	if !t.After(a.Meta.Seen) {
		return false
	}
	a.Meta.Seen = t
	return true
}

func tipDue(at, now time.Time) time.Time {
	at = at.In(now.Location())
	y, m, d := at.Date()
	ny, nm, nd := now.Date()
	midnight := time.Date(ny, nm, nd+1, 0, 0, 0, 0, now.Location())
	if y != ny || m != nm || d != nd {
		return midnight
	}
	step, age := time.Minute, max(now.Sub(at), 0)
	if age >= time.Hour {
		step = time.Hour
	}
	if next := at.Add((age/step + 1) * step); next.Before(midnight) {
		return next
	}
	return midnight
}

func (sh *shown) stampTip(now time.Time) {
	if sh.gutter == nil || sh.at.IsZero() || now.Before(sh.tipDue) {
		return
	}
	sh.tipDue = tipDue(sh.at, now)
	if t := sentLabel(sh.at, now); t != sh.tip {
		sh.tip = t
		sh.gutter.Tip(t)
	}
}

func newLine() *caution.StackNode {
	return caution.HStack().Gap(10).Align("center").Kids(
		caution.Panel().Height(1).Grow(1).Bg("$accent"),
		caution.Label("new").FontSize(11).Weight(650).Color("$accent"),
		caution.Panel().Height(1).Grow(1).Bg("$accent"),
	)
}

func (f *focusView) arrive() {
	s := f.a.Snapshot()
	if f.newAt < 0 {
		f.newAt = newSince(s.Entries, s.Meta.Seen)
		f.placeNew()
	}
	f.viewing = f.v.s != nil && f.v.s.Focused()
	f.keepSeen(s.Entries)
}

func (f *focusView) depart() {
	if f.viewing {
		f.keepSeen(f.a.Snapshot().Entries)
	}
	f.viewing = false
	go f.v.hub.save()
}

func (f *focusView) keepSeen(es []Entry) {
	if f.viewing && f.a.markSeen(newestAt(es)) {
		f.v.showSeen(f.a)
	}
}

func (f *focusView) placeNew() {
	if f.newAt < 0 || f.newAt >= len(f.shown) || f.newLine != nil {
		return
	}
	sh := f.shown[f.newAt]
	if !sh.built() {
		return
	}
	for row := caution.Node(sh.gutter); row.Parent() != nil; row = row.Parent() {
		if p, ok := row.Parent().(nodeHolder); ok && p.Parent() == f.feed && p != f.more {
			f.newLine = newLine()
			p.Insert(slices.Index(kidsOf(p), row), f.newLine)
			return
		}
	}
}

func (f *focusView) dropNew() {
	if f.newLine != nil {
		f.newLine.Remove()
	}
	f.newLine, f.newAt = nil, -1
}

func (f *focusView) newBefore(i int) {
	if i == f.newAt && f.newLine == nil {
		f.newLine = newLine()
		f.list.Add(f.newLine)
	}
}
