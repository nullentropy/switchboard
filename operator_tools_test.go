package main

import (
	"slices"
	"strings"
	"testing"
)

func TestAgencyMode(t *testing.T) {
	a, _ := stubAgent(t)
	above := func(mode, granted string) bool {
		return slices.ContainsFunc(a.hub.startReasons("", a.Meta.Cwd, mode, granted), func(w string) bool { return strings.Contains(w, " is above ") })
	}
	for _, c := range []struct {
		mode, granted string
		want          bool
	}{
		{"acceptEdits", "", true},
		{"acceptEdits", "acceptEdits", false},
		{"auto", "acceptEdits", true},
		{"plan", "plan", false},
		{"bypassPermissions", "bypassPermissions", true},
	} {
		if got := above(c.mode, c.granted); got != c.want {
			t.Errorf("%s with %q: %v", c.mode, c.granted, got)
		}
	}
}

func TestHandoffBrief(t *testing.T) {
	s := Snapshot{Branch: "switchboard/towel-1a2b", Entries: []Entry{
		{Kind: EntryUser, Text: "Find a towel for Arthur"},
		{Kind: EntryAssistant, Text: "Looking"},
		{Kind: EntryUser, Text: "Hurry, the Vogons"},
		{Kind: EntryAssistant, Text: "Packed the beach towel"},
	}}
	s.Meta.ID, s.Meta.Title, s.Meta.Goal, s.Meta.Cwd = "1a2b3c4d", "Towel", "Leave Earth", "/src/guide"
	w := sessionWork{Files: []fileWork{{Path: "bag.txt", Status: "uncommitted"}}}
	got := handoffBrief(s, w, "Add a toothbrush", true)
	for _, want := range []string{`"Towel" (1a2b3c4d)`, "Goal: Leave Earth", "Folder: /src/guide", "Branch: switchboard/towel-1a2b",
		"branched from switchboard/towel-1a2b", "Its first prompt:\nFind a towel for Arthur", "Its last reply:\nPacked the beach towel",
		"- uncommitted bag.txt", "The user's instruction:\nAdd a toothbrush"} {
		if !strings.Contains(got, want) {
			t.Errorf("brief lacks %q:\n%s", want, got)
		}
	}
	if got := handoffBrief(s, sessionWork{}, "", false); strings.Contains(got, "branched from") || !strings.Contains(got, "edited no files") || !strings.Contains(got, "Carry on") {
		t.Errorf("idle brief:\n%s", got)
	}
}

func TestHandoffFolder(t *testing.T) {
	a, _ := namedStub(t, "Towel")
	m := &mcpServer{hub: a.hub}
	args := map[string]any{"prompt": "Add a toothbrush"}
	if err := m.handOff(a, args); err != nil {
		t.Fatal(err)
	}
	if args["folder"] != a.Meta.Cwd || args["worktree"] != false || args["base"] != nil {
		t.Fatalf("idle source: %v", args)
	}
	a.Send("Find a towel")
	a.mu.Lock()
	a.Branch = "switchboard/towel"
	a.mu.Unlock()
	args = map[string]any{"prompt": "Add a toothbrush"}
	if err := m.handOff(a, args); err != nil {
		t.Fatal(err)
	}
	if args["worktree"] != true || args["base"] != "switchboard/towel" {
		t.Fatalf("working source: %v", args)
	}
	args = map[string]any{"prompt": "x", "folder": "/elsewhere"}
	if err := m.handOff(a, args); err != nil {
		t.Fatal(err)
	}
	if _, set := args["worktree"]; set {
		t.Fatalf("other folder: %v", args)
	}
}

func TestOperatorNames(t *testing.T) {
	a, _ := stubAgent(t)
	m := &mcpServer{hub: a.hub}
	if _, err := m.call("create_operator", map[string]any{"name": "Zaphod", "specialty": "tests"}); err != nil {
		t.Fatal(err)
	}
	o, ok := m.hub.Settings().operatorNamed("@zaphod")
	if !ok || !o.AutoPick || o.agency() != agencyWorker {
		t.Fatalf("created %+v", o)
	}
	for _, name := range []string{"ZAPHOD", "Dispatcher", " "} {
		if _, err := m.call("create_operator", map[string]any{"name": name}); err == nil {
			t.Errorf("create %q was allowed", name)
		}
	}
	if _, err := m.call("update_operator", map[string]any{"operator": "zaphod", "auto_pick": false, "agency": "advisor"}); err != nil {
		t.Fatal(err)
	}
	if o, _ = m.hub.Settings().operatorNamed("Zaphod"); o.AutoPick || o.Specialty != "tests" || o.mode() != "plan" {
		t.Fatalf("updated %+v", o)
	}
}

func TestOperatorIcon(t *testing.T) {
	var o Operator
	if err := setOperatorFields(&o, map[string]any{"icon": " Rocket "}); err != nil || o.Icon != "rocket" {
		t.Fatalf("rocket: %v %q", err, o.Icon)
	}
	if err := setOperatorFields(&o, map[string]any{"icon": "dragon"}); err == nil {
		t.Fatal("dragon accepted")
	}
	if got := operatorGlyph(Operator{}); got != operatorIcons[0].glyph {
		t.Fatalf("default %q", got)
	}
}
