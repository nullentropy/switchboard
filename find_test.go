package main

import (
	"testing"

	caution "github.com/nullentropy/caution"
)

func TestFindMarks(t *testing.T) {
	spans := []caution.Span{{Text: "Zaphod met "}, {Text: "ZAPHOD", Bold: true}, {Text: " on Magrathea"}}
	rs := findIn(nil, lowerText(spans), "zaphod")
	if len(rs) != 2 || rs[1] != [2]int{11, 17} {
		t.Fatalf("ranges %v", rs)
	}
	out := markSpans(spans, rs, 1)
	want := []caution.Span{
		{Text: "Zaphod", Bg: "$needBg", Color: "$ink"},
		{Text: " met "},
		{Text: "ZAPHOD", Bold: true, Bg: "$stNeed", Color: "$bg"},
		{Text: " on Magrathea"},
	}
	if len(out) != len(want) {
		t.Fatalf("got %+v", out)
	}
	for i := range want {
		if out[i] != want[i] {
			t.Fatalf("span %d: got %+v want %+v", i, out[i], want[i])
		}
	}
	across := markSpans(spans, findIn(nil, lowerText(spans), "met zap"), -1)
	if across[1].Text != "met " || across[2].Text != "ZAP" || across[2].Bg != "$needBg" || across[3].Text != "HOD" {
		t.Fatalf("across spans %+v", across)
	}
}

func findIn3(t *testing.T, entries ...Entry) (*View, *Agent, *findBar) {
	t.Helper()
	h := testHub(t, nil, "")
	a := wallSession(t, h, Meta{Title: "Deep Thought", Cwd: t.TempDir()})
	for _, e := range entries {
		a.mu.Lock()
		i := a.addEntry(e)
		if e.Kind == EntryTool {
			a.toolIdx[e.ID] = i
		}
		a.mu.Unlock()
	}
	v := newTestView(h)
	v.showFocus(a)
	v.focus.find.open()
	return v, a, v.focus.find
}

func TestFindSeesToolCalls(t *testing.T) {
	_, _, b := findIn3(t,
		Entry{Kind: EntryUser, Text: "Where is my towel?"},
		Entry{ID: "toolu_1", Kind: EntryTool, Tool: "Bash", Text: "ls /heart-of-gold", Detail: "towel\nbabel fish"})
	for _, q := range []string{"heart-of-gold", "babel"} {
		b.search(q)
		if len(b.hits) != 1 || b.hits[0].entry != 1 {
			t.Fatalf("searching %q gave %v, want one hit in the command's row", q, b.hits)
		}
	}
}
