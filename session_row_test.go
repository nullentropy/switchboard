package main

import (
	"slices"
	"testing"
	"time"

	"switchboard/widget"
)

func TestStatusDigest(t *testing.T) {
	t0 := time.Date(2026, 5, 25, 9, 0, 0, 0, time.UTC)
	at := func(m int) time.Time { return t0.Add(time.Duration(m) * time.Minute) }
	es := []Entry{
		{Kind: EntryUser, Text: "Where is my towel?", At: at(0)},
		{Kind: EntryTool, Tool: "Grep", Text: "towel", At: at(1)},
		{Kind: EntryTool, Tool: "Read", Text: "/ship/heart_of_gold.go", At: at(2)},
		{Kind: EntryAssistant, Text: "On the bridge.", At: at(3)},
		{Kind: EntryUser, Text: "Make tea.", At: at(4)},
		{Kind: EntryTool, Tool: "Bash", Text: "nutrimatic --tea", Failed: true, At: at(5)},
		{Kind: EntryTool, Tool: "Edit", Text: "/ship/tea.go", At: at(6)},
		{Kind: EntryTool, Tool: "Bash", Text: "make tea", BG: true, At: at(7)},
		{Kind: EntryAssistant, Text: "Almost, but not quite, entirely unlike tea.", At: at(8)},
		{Kind: EntryUser, Text: reflectLead + " Look back.", At: at(9)},
		{Kind: EntryAssistant, Text: "Noted for next time.", At: at(10)},
		{Kind: EntryWidget, Widget: &widget.Widget{Kind: "table", Title: "Tea stock"}, At: at(11)},
	}
	a := newAgent(nil, Meta{})
	for n := range len(es) + 1 {
		a.Entries = es[:n]
		for m := -1; m <= len(es); m++ {
			a.Meta.Seen = time.Time{}
			if m >= 0 {
				a.Meta.Seen = at(m)
			}
			s := a.Status()
			if want := newSince(es[:n], a.Meta.Seen) >= 0; s.Unseen != want {
				t.Fatalf("%d entries seen at minute %d: unseen is %v, want %v", n, m, s.Unseen, want)
			}
			if s.EntryCount != n || s.Reply != lastReply(es[:n]) {
				t.Fatalf("%d entries: count %d, reply %q, want reply %q", n, s.EntryCount, s.Reply, lastReply(es[:n]))
			}
		}
	}

	s := a.Status()
	if s.Reply != "Almost, but not quite, entirely unlike tea." {
		t.Errorf("reply is %q, want the last answer to a message the user sent", s.Reply)
	}
	want := []toolStep{
		{Tool: "Read", Text: "/ship/heart_of_gold.go"},
		{Tool: "Bash", Text: "nutrimatic --tea", Failed: true},
		{Tool: "Edit", Text: "/ship/tea.go"},
		{Tool: "Bash", Text: "make tea", BG: true},
	}
	if !slices.Equal(s.Steps, want) {
		t.Errorf("steps are %+v, want %+v", s.Steps, want)
	}
	if s.Latest != (latestOutput{Kind: EntryWidget, Text: "table", Title: "Tea stock"}) {
		t.Errorf("latest output is %+v, want the table", s.Latest)
	}
	a.Entries = es[:11]
	if got := a.Status().Latest; got != (latestOutput{Kind: EntryAssistant, Text: "Noted for next time."}) {
		t.Errorf("latest output is %+v, want the newest reply", got)
	}
	a.Entries = es[:10]
	if got := a.Status().Latest; got != (latestOutput{}) {
		t.Errorf("latest output is %+v, want none after a new message", got)
	}
}
