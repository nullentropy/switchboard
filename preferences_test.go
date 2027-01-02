package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"switchboard/opmem"
)

func setPreference(t *testing.T, h *Hub, root, text string) {
	t.Helper()
	if err := h.savePreference(root, text); err != nil {
		t.Fatal(err)
	}
}

func TestPreferencesScope(t *testing.T) {
	root := testRepo(t)
	sub := filepath.Join(root, "magrathea")
	repo := repoRoot("", sub)
	if repo == "" {
		t.Fatal("missing repository")
	}
	tree := filepath.Join(t.TempDir(), "tree")
	if _, err := git(root, nil, "worktree", "add", "--detach", tree); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), "state.json")
	h := testHub(t, nil, path)
	setPreference(t, h, "", "general-42")
	setPreference(t, h, repo, "local-42")
	other := filepath.Join(t.TempDir(), filepath.Base(repo))
	setPreference(t, h, other, "other-42")
	h.Close()
	h = testHub(t, nil, path)
	h.loading.Wait()
	for _, tc := range []struct {
		name             string
		meta             Meta
		general, project bool
	}{
		{"subfolder", Meta{Repo: repoRoot("", sub)}, true, true},
		{"worktree", Meta{Repo: repoRoot("", tree)}, true, true},
		{"different clone", Meta{Repo: other}, true, false},
		{"nested repo", Meta{Repo: sub}, true, false},
		{"no repo", Meta{}, true, false},
		{"remote", Meta{Host: "away", Repo: repo}, false, false},
		{"cloud", Meta{Cloud: &CloudRef{}, Repo: repo}, false, false},
	} {
		got := newAgent(h, tc.meta).Preferences()
		if strings.Contains(got, "general-42") != tc.general || strings.Contains(got, "local-42") != tc.project || strings.Contains(got, "other-42") != (tc.meta.Repo == other) {
			t.Errorf("%s: %q", tc.name, got)
		}
	}
	prompt := newAgent(h, Meta{Repo: repo}).Preferences()
	for _, part := range []string{"current instructions", "repository constraints", "higher-priority rules", "over conflicting provider recollections", "Repository preferences take precedence over general preferences", "grant no permissions"} {
		if !strings.Contains(prompt, part) {
			t.Errorf("missing %q in %s", part, prompt)
		}
	}
	b, err := json.Marshal(buildSetup(h.Settings(), nil, nil))
	if err != nil || strings.Contains(string(b), "-42") {
		t.Fatalf("preferences in setup: %s %v", b, err)
	}
	setPreference(t, h, repo, "edited-42")
	setPreference(t, h, "", " ")
	if err := h.savePreference(repo, strings.Repeat("x", preferenceLimit+1)); err == nil {
		t.Fatal("accepted oversize entry")
	}
	h.Close()
	s, _, err := readState(path)
	if err != nil || len(s.Settings.Preferences) != 2 || s.Settings.Preferences[repo] != "edited-42" {
		t.Fatalf("saved preferences %v %v", s.Settings.Preferences, err)
	}
}

func TestPreferencesDelivery(t *testing.T) {
	for _, provider := range providers {
		t.Run(provider, func(t *testing.T) {
			t.Setenv("SWITCHBOARD_FAKE", provider)
			t.Setenv("SWITCHBOARD_FAKE_PROMPTS", "1")
			record := filepath.Join(t.TempDir(), "calls")
			t.Setenv("SWITCHBOARD_FAKE_ARGS", record)
			self, err := os.Executable()
			if err != nil {
				t.Fatal(err)
			}
			h := testHub(t, map[string]string{provider: self}, "")
			t.Cleanup(h.StopAll)
			h.loading.Wait()
			h.mcp = &mcpServer{hub: h, base: "http://x/mcp/", tokens: map[string]*Agent{}, byAgent: map[*Agent]string{}}
			h.Dispatcher.extraArgs = h.dispatcherMCPArgs
			h.UpdateSettings(func(s *Settings) { s.DispatcherProvider = provider })
			repo := t.TempDir()
			a := wallSession(t, h, Meta{Provider: provider, Cwd: repo, Repo: repo, Mode: "default"})
			setPreference(t, h, "", "general-42")
			setPreference(t, h, repo, "private-42")
			dispatcherTurn(t, a, "Find my towel")
			got := read(t, record)
			if strings.Count(got, "general-42") != 1 || strings.Count(got, "private-42") != 1 || !strings.Contains(got, sessionPrompt) {
				t.Fatalf("session: %s", got)
			}
			setPreference(t, h, repo, "edited-42")
			dispatcherTurn(t, a, "Ask Ford")
			got = read(t, record)
			if strings.Count(got, "edited-42") != 1 || strings.Count(got, "private-42") != 1 {
				t.Fatalf("edited: %s", got)
			}
			dispatcherTurn(t, h.Dispatcher, "Call Marvin")
			got = read(t, record)
			if strings.Count(got, "general-42") != 3 || strings.Count(got, "edited-42") != 1 || !strings.Contains(got, dispatcherPrompt) {
				t.Fatalf("dispatcher: %s", got)
			}
			setPreference(t, h, repo, "")
			setPreference(t, h, "", "")
			old := a.proc()
			dispatcherTurn(t, a, "Ask Zaphod")
			if a.proc() == old || strings.Count(read(t, record), "general-42") != 3 {
				t.Fatal("removed preferences still active")
			}
		})
	}
}

func TestPreferencesPrivacy(t *testing.T) {
	h := testHub(t, nil, "")
	op, err := h.SaveOperator(Operator{Name: "Ford", Personality: "only-Ford"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := operatorStore(op.ID).Put(opmem.Entry{Scope: opmem.General, Body: "private-towel"}); err != nil {
		t.Fatal(err)
	}
	setPreference(t, h, "", "shared-42")
	for _, a := range []*Agent{newAgent(h, Meta{Operator: op.ID, Cwd: t.TempDir()}), newAgent(h, Meta{}), h.Dispatcher} {
		got := strings.Join(a.MCPArgs(), " ")
		if !strings.Contains(got, "shared-42") || strings.Contains(got, "private-towel") != (a.Meta.Operator == op.ID) || strings.Contains(got, "only-Ford") != (a.Meta.Operator == op.ID) {
			t.Fatal(got)
		}
		if a.Meta.Operator == "" {
			if _, err := a.Memory(map[string]any{"action": "search"}); err == nil {
				t.Fatal("ordinary session accessed operator memory")
			}
		}
	}
}
