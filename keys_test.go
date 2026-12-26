package main

import (
	"slices"
	"testing"

	"switchboard/platform"
)

func TestKeyDefaults(t *testing.T) {
	m := newKeymap(nil)
	if c := m.conflicts(); len(c) > 0 {
		t.Fatalf("default conflicts: %v", c)
	}
	v := &View{}
	app, rev := v.keyRuns(), v.reviewRuns()
	for _, a := range m.acts {
		if a.id == "back" {
			continue
		}
		if a.scope&scopeApp != 0 && app[a.id] == nil || a.scope == scopeReview && rev[a.id] == nil {
			t.Errorf("%s has no handler", a.id)
		}
	}
}

func TestKeyOverride(t *testing.T) {
	mod := platform.ModKey
	m := newKeymap(map[string][]string{"palette": {mod + "+p"}, "rename": {}, "back": {"q"}})
	if got := m.keys["palette"]; !slices.Equal(got, []string{mod + "+p"}) {
		t.Fatalf("palette = %v", got)
	}
	if len(m.keys["rename"]) != 0 || !m.changed("rename") {
		t.Fatalf("rename = %v", m.keys["rename"])
	}
	if !slices.Equal(m.keys["back"], []string{"escape"}) {
		t.Fatalf("back = %v", m.keys["back"])
	}
	over := m.with("palette", newKeymap(nil).keys["palette"])
	if _, ok := over["palette"]; ok || len(over["rename"]) != 0 || len(over) != 1 {
		t.Fatalf("with = %v", over)
	}
}

func TestReplaceKey(t *testing.T) {
	ks := []string{"shift+/", "?", "shift+?", "f1"}
	for _, c := range []struct {
		idx  int
		c    string
		want []string
	}{
		{1, "f2", []string{"f2", "f1"}}, {0, "", []string{"f1"}}, {-1, "f1", ks}, {3, "?", []string{"shift+/", "?", "shift+?"}},
	} {
		if got := replaceKey(ks, c.idx, c.c); !slices.Equal(got, c.want) {
			t.Errorf("%d %q = %v, want %v", c.idx, c.c, got, c.want)
		}
	}
}

func TestKeyTake(t *testing.T) {
	m := newKeymap(nil)
	n := newKeymap(m.take("rename", "j", []string{"j"}))
	if len(n.keys["next"]) != 0 || !slices.Equal(n.keys["rvNext"], []string{"j"}) || !slices.Equal(n.keys["rename"], []string{"j"}) {
		t.Fatalf("next %v rvNext %v rename %v", n.keys["next"], n.keys["rvNext"], n.keys["rename"])
	}
	if c := n.conflicts(); len(c) > 0 {
		t.Fatalf("conflicts after take: %v", c)
	}
	k := newKeymap(map[string][]string{"rename": {"j"}})
	if c := k.conflicts(); !slices.Contains(c["rename"], "next") || slices.Contains(c["rename"], "rvNext") {
		t.Fatalf("conflicts = %v", c)
	}
}

func TestCheckKey(t *testing.T) {
	mod := platform.ModKey
	for _, c := range []string{mod + "+c", mod + "+shift+z", "escape", "shift+up", "alt+backspace", "tab"} {
		if _, err := checkKey(nil, c); err == nil {
			t.Errorf("%s allowed", c)
		}
	}
	if _, err := checkKey([]string{normCombo(mod + "+backspace")}, mod+"+backspace"); err != nil {
		t.Errorf("default refused: %v", err)
	}
	if note, err := checkKey(nil, "x"); err != nil || note == "" {
		t.Errorf("plain x: %q %v", note, err)
	}
	if note, err := checkKey(nil, mod+"+shift+p"); err != nil || note != "" {
		t.Errorf("chord: %q %v", note, err)
	}
}

func TestGridMove(t *testing.T) {
	rows := []navRow{{[]int{0}, 1}, {[]int{1}, 1}, {[]int{2, 3, 4}, 3}, {[]int{5}, 3}, {[]int{6, 7, 8, 9}, 4}}
	for _, c := range []struct {
		cur  int
		dir  string
		want int
	}{
		{-1, "down", 0}, {-1, "up", 9}, {0, "up", 0}, {1, "down", 2},
		{4, "down", 5}, {4, "right", 5}, {2, "left", 1}, {0, "left", 0}, {9, "right", 9},
		{5, "down", 6}, {9, "up", 5}, {3, "up", 1}, {8, "up", 5},
	} {
		if got := gridMove(rows, c.cur, c.dir); got != c.want {
			t.Errorf("%d %s = %d, want %d", c.cur, c.dir, got, c.want)
		}
	}
}
