package main

import (
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	caution "github.com/nullentropy/caution"
	"github.com/nullentropy/caution/terminal/ui"
	"github.com/nullentropy/caution/wire"

	"switchboard/widget"
)

func windowView(t *testing.T, open *Agent, sessions ...*Agent) *View {
	t.Helper()
	if len(sessions) == 0 {
		sessions = []*Agent{{}}
	}
	d := open
	if slices.Contains(sessions, open) {
		d = &Agent{}
	}
	v := railView(d, sessions...)
	v.focus = nil
	v.header, v.statsRow, v.compact, v.headBrand = caution.Panel(), caution.Panel(), caution.Panel(), caution.HStack()
	v.layoutBoard()
	v.openFocus(open)
	return v
}

func builtCount(f *focusView) int {
	n := 0
	for i := range f.shown {
		if f.shown[i].built() {
			n++
		}
	}
	return n
}

func askTexts(n *caution.Node) []string {
	var out []string
	if n.Type() == wire.RichText {
		if spans, ok := n.Prop("spans").([]caution.Span); ok && len(spans) == 1 && strings.HasPrefix(spans[0].Text, "How are") {
			out = append(out, spans[0].Text)
		}
	}
	for _, k := range n.Children() {
		out = append(out, askTexts(k)...)
	}
	return out
}

func earlierLabel(f *focusView) string {
	var find func(n *caution.Node) string
	find = func(n *caution.Node) string {
		if s, ok := n.Prop("label").(string); ok && strings.HasPrefix(s, "Show ") {
			return s
		}
		for _, k := range n.Children() {
			if s := find(k); s != "" {
				return s
			}
		}
		return ""
	}
	return find(f.more)
}

func TestALongConversationOpensWithOnlyItsNewestEntries(t *testing.T) {
	d := &Agent{Entries: longConversation(2000)}
	f := windowView(t, d).focus
	if got := builtCount(f); got > openWindow+10 {
		t.Fatalf("opening built %d of 2000 entries, want about %d", got, openWindow)
	}
	if len(f.shown) != 2000 {
		t.Fatalf("the conversation tracks %d entries, want 2000", len(f.shown))
	}
	if !f.shown[1999].built() || f.shown[f.from-1].built() || !f.shown[f.from].built() {
		t.Fatalf("the built entries are not the newest ones (from %d)", f.from)
	}
	if want := fmt.Sprintf("Show %d earlier", f.from-f.earlier[0].lo); earlierLabel(f) != want {
		t.Errorf("the top row reads %q, want %q", earlierLabel(f), want)
	}
}

func TestTheOpeningWindowNeverSplitsARunOfToolSteps(t *testing.T) {
	es := longConversation(2000)
	for _, want := range []int{1999, 1500, 37} {
		got := runStart(es, want)
		if got > want || (got > 0 && es[got].Kind == EntryTool && es[got-1].Kind == EntryTool) {
			t.Errorf("a window starting near %d starts at %d, inside a run of tool steps", want, got)
		}
	}
}

func TestShowEarlierAddsOlderEntriesAboveInOrderUntilAllAreShown(t *testing.T) {
	d := &Agent{Entries: longConversation(2000)}
	f := windowView(t, d).focus
	var want []string
	for _, e := range d.Entries {
		if e.Kind == EntryUser {
			want = append(want, e.Text)
		}
	}
	for range 20 {
		if f.from == 0 {
			break
		}
		f.showEarlier()
		if got := askTexts(f.feed); !slices.Equal(got, want[len(want)-len(got):]) {
			t.Fatalf("after showing earlier entries the messages are out of order: first %q", got[0])
		}
	}
	if f.from != 0 || builtCount(f) != 2000 {
		t.Fatalf("after showing everything, %d of 2000 entries are built", builtCount(f))
	}
	if got := askTexts(f.feed); !slices.Equal(got, want) {
		t.Fatalf("the whole conversation shows %d messages, want %d in order", len(got), len(want))
	}
	if earlierLabel(f) != "" {
		t.Error("the Show earlier row is still there with nothing left to show")
	}
}

func TestEntriesArrivingWhileOpenAreAddedAtTheBottom(t *testing.T) {
	d := &Agent{Entries: longConversation(2000)}
	f := windowView(t, d).focus
	built := builtCount(f)
	d.Entries = append(d.Entries, Entry{Kind: EntryUser, Text: "How are we now?"})
	f.update(d.Snapshot())
	if builtCount(f) != built+1 || !f.shown[2000].built() {
		t.Fatal("a new entry was not added")
	}
	kids := f.list.Children()
	if got := askTexts(kids[len(kids)-1]); !slices.Equal(got, []string{"How are we now?"}) {
		t.Fatalf("the newest row shows %q, want the new message", got)
	}
}

func TestEntriesThatArrivedWhileClosedShowWhenTheConversationOpensAgain(t *testing.T) {
	d, s := &Agent{Entries: longConversation(2000)}, &Agent{Entries: longConversation(20)}
	v := windowView(t, d, s)
	v.switchTo(s)
	d.Entries = append(d.Entries, Entry{Kind: EntryUser, Text: "How are we now?"})
	v.switchTo(d)
	f := v.focus
	kids := f.list.Children()
	if got := askTexts(kids[len(kids)-1]); !slices.Equal(got, []string{"How are we now?"}) {
		t.Fatalf("the newest row shows %q, want the message that arrived while closed", got)
	}
}

func TestAWidgetChangedBeforeItsEntriesAreShownAppearsInItsNewestForm(t *testing.T) {
	d := &Agent{Entries: longConversation(2000)}
	f := windowView(t, d).focus
	i := slices.IndexFunc(d.Entries, func(e Entry) bool { return e.Kind == EntryWidget })
	if f.shown[i].built() {
		t.Fatal("the first widget should start outside the window")
	}
	d.Entries[i].Widget = &widget.Widget{ID: d.Entries[i].Widget.ID, Kind: "keyvalue", Title: "Updated title",
		KeyValue: &widget.KeyValue{Items: []widget.Item{{Key: "a", Value: "b"}}}}
	d.Entries[i].Rev++
	f.update(d.Snapshot())
	for f.from > i {
		f.showEarlier()
	}
	if got := spanTexts(f.shown[i].body); !slices.Contains(got, "Updated title") {
		t.Fatalf("the widget shows %q, want its updated title", got)
	}
}

func TestRestoreUsesTheMessagesPlaceInTheWholeConversation(t *testing.T) {
	s := &Agent{Entries: longConversation(2000)}
	users := 0
	for _, e := range s.Entries {
		if e.Kind == EntryUser {
			users++
		}
	}
	for k := range users {
		s.Meta.Checkpoints = append(s.Meta.Checkpoints, fmt.Sprintf("cp%d", k))
	}
	f := windowView(t, s, s).focus
	f.showEarlier()
	if len(f.asks) == 0 {
		t.Fatal("no user rows were built")
	}
	for _, u := range f.asks {
		want := 0
		fmt.Sscanf(u.text, "How are the sessions doing? (%d)", &want)
		if u.n != want/10 || !u.done {
			t.Errorf("%q restores to checkpoint %d, want %d", u.text, u.n, want/10)
		}
	}
}

func TestADraftSurvivesSwitchingAwayFromALongConversationAndBack(t *testing.T) {
	d, s := &Agent{Entries: longConversation(2000)}, &Agent{Entries: longConversation(20)}
	v := windowView(t, d, s)
	v.hub.drafts = map[*Agent]Draft{}
	v.focus.composer.SetValueNow("half a thought")
	v.focus.keepDraft()
	v.switchTo(s)
	v.switchTo(d)
	if got := valueOf(v.focus.composer); got != "half a thought" {
		t.Fatalf("the draft reads %q after switching back", got)
	}
}

func focusScroll(w ui.Widget) *ui.ScrollView {
	if sv, ok := w.(*ui.ScrollView); ok && sv.StickBottom {
		return sv
	}
	for _, k := range w.Base().Kids {
		if sv := focusScroll(k); sv != nil {
			return sv
		}
	}
	return nil
}

func TestALongConversationOpensScrolledToTheBottom(t *testing.T) {
	r := newOpenRig(t, 2000, 20)
	r.open(r.disp)
	sv := focusScroll(r.u.Root)
	if sv == nil {
		t.Fatal("no conversation scroll view on the client")
	}
	if max := sv.ContentH - sv.Bounds.H; max <= 0 || sv.ScrollY < max-1 {
		t.Fatalf("the conversation opened at %v of %v, want the bottom", sv.ScrollY, max)
	}
}

func TestShowEarlierEndsTheViewJustAboveTheMessageThatWasAtTheTop(t *testing.T) {
	r := newOpenRig(t, 2000, 20)
	r.open(r.disp)
	first := r.disp.Entries[r.v.focus.from]
	if first.Kind != EntryUser {
		t.Fatalf("the window should start at a user message, got kind %v", first.Kind)
	}
	sv := focusScroll(r.u.Root)
	sv.ScrollY = 0
	r.u.InvalidateAll()
	r.frame()
	done := make(chan struct{})
	r.v.s.Update(func() {
		r.v.focus.showEarlier()
		close(done)
	})
	<-done
	<-r.wake
	r.cl.Pump()
	for range 20 {
		r.frame()
		time.Sleep(20 * time.Millisecond)
	}
	row := richTextOf(sv, first.Text)
	if row == nil {
		t.Fatal("the message that was at the top is gone")
	}
	bottom := sv.Bounds.Y + sv.Bounds.H
	if y := row.Base().Bounds.Y; y < bottom || y > bottom+40 {
		t.Fatalf("the message that was at the top is at y=%v, want just below the view's bottom %v", y, bottom)
	}
}

func richTextOf(w ui.Widget, text string) *ui.RichText {
	if rt, ok := w.(*ui.RichText); ok && rt.Text() == text {
		return rt
	}
	for _, k := range w.Base().Kids {
		if hit := richTextOf(k, text); hit != nil {
			return hit
		}
	}
	return nil
}

func spanTexts(n *caution.Node) []string {
	var out []string
	if spans, ok := n.Prop("spans").([]caution.Span); ok {
		for _, sp := range spans {
			out = append(out, sp.Text)
		}
	}
	for _, k := range n.Children() {
		out = append(out, spanTexts(k)...)
	}
	return out
}
