package main

import (
	"slices"
	"strings"
	"testing"

	"switchboard/driver"
)

func testIndex(t *testing.T) *searchIndex {
	dir := t.TempDir()
	return &searchIndex{state: map[*Agent]*indexState{}, dir: func() string { return dir }}
}

func hitsAt(t *testing.T, x *searchIndex, a *Agent, q string) []searchHit {
	t.Helper()
	if err := x.refresh(a); err != nil {
		t.Fatal(err)
	}
	found := x.scan([]*Agent{a}, searchNeedle(q))
	if len(found) == 0 {
		return nil
	}
	return found[0].hits
}

func TestSearchIndex(t *testing.T) {
	x := testIndex(t)
	a := newAgent(nil, Meta{ID: "heart-of-gold"})
	a.Entries = []Entry{
		{Kind: EntryUser, Text: "Where is my Towel?"},
		{Kind: EntryAssistant, Text: "Your **towel** is by the towel rack."},
		{Kind: EntryTool, Tool: "Bash", Text: "ls /ship", Detail: "towel\nbabel fish"},
	}
	hits := hitsAt(t, x, a, "TOWEL")
	var got []int
	for _, h := range hits {
		got = append(got, h.entry)
	}
	if want := []int{0, 1, 2}; !slices.Equal(got, want) {
		t.Fatalf("hits in entries %v, want %v", got, want)
	}
	if h := hits[1]; len(h.marks) != 2 || h.snip[h.marks[1][0]:h.marks[1][1]] != "towel" {
		t.Fatalf("snippet %q marks %v", h.snip, h.marks)
	}
	if hits[2].tool != "Bash" {
		t.Fatalf("tool %q", hits[2].tool)
	}
	if n := len(findIn(nil, indexEntry(a.Entries[1]).low, "towel")); n != 2 {
		t.Fatalf("find sees %d matches in entry 1, the index 2", n)
	}

	a.Entries = append(a.Entries, Entry{Kind: EntryAssistant, Text: "Don't panic."})
	if h := hitsAt(t, x, a, "panic"); len(h) != 1 || h[0].entry != 3 {
		t.Fatalf("appended entry: %+v", h)
	}
	a.Entries[2].Detail = "improbability drive"
	a.revise(2)
	if h := hitsAt(t, x, a, "babel"); len(h) != 0 {
		t.Fatalf("revised entry still matches: %+v", h)
	}
	if h := hitsAt(t, x, a, "panic"); len(h) != 1 || h[0].entry != 3 {
		t.Fatalf("entry after a revised one: %+v", h)
	}
	a.Entries = []Entry{{Kind: EntryUser, Text: "So long"}}
	a.cleared++
	if h := hitsAt(t, x, a, "panic"); len(h) != 0 {
		t.Fatalf("cleared entries still match: %+v", h)
	}
	if h := hitsAt(t, x, a, "so long"); len(h) != 1 {
		t.Fatalf("after clear: %+v", h)
	}
}

func TestSearchUnicode(t *testing.T) {
	x := testIndex(t)
	a := newAgent(nil, Meta{ID: "magrathea"})
	a.Entries = []Entry{{Kind: EntryUser, Text: "Über Slartibartfaß’s FJORDS"}}
	h := hitsAt(t, x, a, "fjords")
	if len(h) != 1 {
		t.Fatalf("hits %+v", h)
	}
	m := h[0].marks
	if r := []rune(h[0].snip); len(m) != 1 || string(r[m[0][0]:m[0][1]]) != "FJORDS" {
		t.Fatalf("snippet %q marks %v", h[0].snip, m)
	}
}

func TestCodexRollout(t *testing.T) {
	src := strings.Join([]string{
		`{"type":"session_meta","payload":{"id":"t1"}}`,
		`{"type":"event_msg","payload":{"type":"item_completed","item":{"type":"UserMessage","id":"u1","content":[{"type":"text","text":"Find the towel"}]}}}`,
		`{"type":"event_msg","payload":{"type":"item_completed","item":{"type":"CommandExecution","id":"c1","command":["/bin/zsh","-lc","ls /ship"],"status":"completed","aggregated_output":"towel"}}}`,
		`{"type":"event_msg","payload":{"type":"item_completed","item":{"type":"AgentMessage","id":"m1","content":[{"type":"Text","text":"It is in the ship."}]}}}`,
	}, "\n")
	a := newAgent(nil, Meta{ID: "c", Provider: "codex"})
	a.drv.(*driver.Codex).ReplayRollout(a, strings.NewReader(src))
	var kinds []EntryKind
	for _, e := range a.Entries {
		kinds = append(kinds, e.Kind)
	}
	if len(a.Entries) != 3 || kinds[0] != EntryUser || kinds[1] != EntryTool || kinds[2] != EntryAssistant || a.Entries[1].Detail != "towel" {
		t.Fatalf("entries %+v", a.Entries)
	}
}
