package main

import (
	"encoding/json"
	"reflect"
	"strings"
	"testing"
	"time"

	"switchboard/opmem"
)

func setupSample() Settings {
	return Settings{
		Theme:      "Dusk",
		UIFont:     "Inter",
		Themes:     map[string]map[string]string{"Dusk": {"bg": "#101010"}},
		Sprites:    map[string]SpriteDef{"Blink": {Frames: [][]string{{"o"}}}},
		Interfaces: map[string]json.RawMessage{"Tall": json.RawMessage(`{"kind":"column"}`)},
		Interface:  "Tall",
		Keys:       map[string][]string{"palette": {"cmd+p"}},
		Model:      "opus",
		NotifyOff:  []string{"done"},
		LastCwd:    "/Users/someone/secret-project",
		WindowW:    1400,
		Accounts:   []Account{{Name: "work", Env: map[string]string{"ANTHROPIC_API_KEY": "sk-ant-SECRET"}}},
		Hosts: []HostConfig{{Name: "box", Kind: "ssh", Target: "me@10.0.0.9", User: "root", Context: "kctx",
			Folder: "/srv/code", Wake: "wakeonlan aa:bb", Cap: 4, Repos: []RepoMap{{Local: "/Users/someone/repo", Remote: "/srv/repo"}},
			Accounts: []Account{{Name: "remote", Env: map[string]string{"TOKEN": "hostSECRET"}}}, Recent: []string{"/srv/recent"}}},
		ApprovedFolders: []HostFolder{{Dir: "/Users/someone/approved"}},
		Operators: []Operator{{ID: "op1", Name: "Rev", Account: "remote", Host: "box", Personality: "terse"},
			{ID: "op2", Name: "Fix", Account: "work"}},
	}
}

func sampleMemory(string) []opmem.Entry {
	return []opmem.Entry{
		{ID: "a1", Scope: opmem.General, Body: "likes small diffs", Session: "sess-1", Created: time.Unix(1, 0)},
		{ID: "a2", Scope: opmem.Repo, Repo: "github.com/x/y", Body: "uses make"},
		{ID: "a3", Scope: opmem.Repo, Repo: "local:/Users/someone/repo", Body: "path note"},
	}
}

func TestSetupNoSecrets(t *testing.T) {
	b, err := json.Marshal(buildSetup(setupSample(), map[string]string{"init.clj": "(+ 1 2)"}, sampleMemory))
	if err != nil {
		t.Fatal(err)
	}
	for _, bad := range []string{"SECRET", "10.0.0.9", "root", "kctx", "/srv", "/Users", "wakeonlan", "sess-1", "path note", "windowW", "lastCwd"} {
		if strings.Contains(string(b), bad) {
			t.Errorf("export holds %q", bad)
		}
	}
	for _, want := range []string{"likes small diffs", "uses make", "(+ 1 2)", "terse"} {
		if !strings.Contains(string(b), want) {
			t.Errorf("export lacks %q", want)
		}
	}
}

func TestSetupRoundTrip(t *testing.T) {
	src := setupSample()
	b, _ := json.Marshal(buildSetup(src, nil, nil))
	f, err := parseSetup(b)
	if err != nil {
		t.Fatal(err)
	}
	dst := Settings{Themes: map[string]map[string]string{"Mine": {"bg": "#000"}}, WindowW: 900,
		Accounts: []Account{{Name: "work", Env: map[string]string{"K": "local"}}}}
	all := func(string) bool { return true }
	plan, _ := mergeSetup(&dst, f, all)
	if len(plan) == 0 {
		t.Fatal("empty plan")
	}
	if dst.Theme != "Dusk" || dst.UIFont != "Inter" || dst.Interface != "Tall" || dst.Model != "opus" ||
		!reflect.DeepEqual(dst.Keys, src.Keys) || !reflect.DeepEqual(dst.Sprites, src.Sprites) ||
		!reflect.DeepEqual(dst.NotifyOff, src.NotifyOff) || dst.Themes["Mine"] == nil || dst.WindowW != 900 {
		t.Fatalf("merged %+v", dst)
	}
	if len(dst.Hosts) != 1 || dst.Hosts[0].Target != "" || dst.Hosts[0].Cap != 4 {
		t.Fatalf("hosts %+v", dst.Hosts)
	}
	if len(dst.Operators) != 2 || dst.Operators[0].Host != "box" || dst.Operators[0].Account != "" || dst.Operators[1].Account != "work" || dst.Accounts[0].Env["K"] != "local" {
		t.Fatalf("operators %+v", dst.Operators)
	}
	if again, _ := mergeSetup(&dst, f, all); len(again) != 0 {
		t.Fatalf("second import changes %v", again)
	}
	bad := strings.Replace(string(b), `"switchboard":"setup"`, `"switchboard":"setup","scripts":{"../x.clj":""}`, 1)
	if _, err := parseSetup([]byte(bad)); err == nil {
		t.Fatal("accepted a script outside the scripts folder")
	}
}
