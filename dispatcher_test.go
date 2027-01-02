package main

import (
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

func fakeDispatcherHub(t *testing.T) (*Hub, string) {
	t.Helper()
	t.Setenv("SWITCHBOARD_FAKE", "claude")
	launches := filepath.Join(t.TempDir(), "launches")
	t.Setenv("SWITCHBOARD_FAKE_ARGS", launches)
	self, _ := os.Executable()
	h := testHub(t, map[string]string{"claude": self}, filepath.Join(t.TempDir(), "state.json"))
	h.Dispatcher.Meta.Cwd = t.TempDir()
	t.Cleanup(h.StopAll)
	return h, launches
}

func launchLines(t *testing.T, path string) []string {
	t.Helper()
	b, _ := os.ReadFile(path)
	s := strings.TrimSpace(string(b))
	if s == "" {
		return nil
	}
	return strings.Split(s, "\n")
}

func flagValue(line, flag string) string {
	f := strings.Fields(line)
	for i := 0; i+1 < len(f); i++ {
		if f[i] == flag {
			return f[i+1]
		}
	}
	return ""
}

func dispatcherTurn(t *testing.T, d *Agent, text string) {
	t.Helper()
	go d.Send(text)
	p := waitFor(t, d, "dispatcher asks", func(s Snapshot) bool { return s.State == NeedsYou }).Pending[0]
	d.Answer(p.ReqID, true, false, nil)
	waitFor(t, d, "dispatcher turn end", func(s Snapshot) bool { return s.State == Done })
}

func TestDispatcherModelPersists(t *testing.T) {
	path := filepath.Join(t.TempDir(), "state.json")
	h := testHub(t, nil, path)
	h.SetDispatcherModel("heart-of-gold")
	if got := testHub(t, nil, path).Dispatcher.Snapshot().Meta.Model; got != "heart-of-gold" {
		t.Fatalf("after a restart the dispatcher model is %q, want heart-of-gold", got)
	}
	h.SetDispatcherModel("")
	if got := testHub(t, nil, path).Dispatcher.Snapshot().Meta.Model; got != "" {
		t.Fatalf("after choosing Default and restarting the dispatcher model is %q, want the CLI default", got)
	}
}

func TestSettingsOffersClaudeModels(t *testing.T) {
	h := testHub(t, nil, "")
	h.claudeModels = []string{"deep-thought", "heart-of-gold"}
	h.settings.Provider = "codex"

	names, sel := h.dispatcherModelChoices()
	if want := []string{"Default", "deep-thought", "heart-of-gold"}; !reflect.DeepEqual(names, want) || sel != 0 {
		t.Fatalf("choices %v selected %d, want %v selected 0", names, sel, want)
	}

	h.SetDispatcherModel("heart-of-gold")
	if _, sel := h.dispatcherModelChoices(); sel != 2 {
		t.Fatalf("selected %d, want heart-of-gold at 2", sel)
	}

	h.SetDispatcherModel("infinite-improbability")
	names, sel = h.dispatcherModelChoices()
	if names[sel] != "infinite-improbability" {
		t.Fatalf("a saved model the CLI no longer lists is not shown: %v selected %d", names, sel)
	}
}

func TestNewModelFromNextTurn(t *testing.T) {
	h, launches := fakeDispatcherHub(t)
	d := h.Dispatcher
	dispatcherTurn(t, d, "what is the answer")
	if l := launchLines(t, launches); len(l) != 1 || flagValue(l[0], "--model") != "" {
		t.Fatalf("first launch %v, want one launch on the CLI default model", l)
	}

	h.SetDispatcherModel("deep-thought")
	dispatcherTurn(t, d, "what is the question")

	l := launchLines(t, launches)
	if len(l) != 2 {
		t.Fatalf("launches %v, want the dispatcher relaunched once", l)
	}
	if got := flagValue(l[1], "--model"); got != "deep-thought" {
		t.Fatalf("relaunch model %q, want deep-thought: %s", got, l[1])
	}
	if got := flagValue(l[1], "--resume"); got != d.Snapshot().Meta.ID {
		t.Fatalf("relaunch resumes %q, want the dispatcher's conversation %s", got, d.Snapshot().Meta.ID)
	}
}

func TestModelChangeWaitsForTurn(t *testing.T) {
	h, launches := fakeDispatcherHub(t)
	d := h.Dispatcher
	go d.Send("build the hyperspace bypass")
	p := waitFor(t, d, "dispatcher asks", func(s Snapshot) bool { return s.State == NeedsYou }).Pending[0]

	h.SetDispatcherModel("heart-of-gold")
	if !d.running() || d.Snapshot().State != NeedsYou {
		t.Fatalf("the dispatcher was stopped mid-turn: state %s", d.Snapshot().State)
	}
	d.Answer(p.ReqID, true, false, nil)
	s := waitFor(t, d, "dispatcher turn end", func(s Snapshot) bool { return s.State == Done })
	if last := s.Entries[len(s.Entries)-1]; last.Text != "decision allow" {
		t.Fatalf("the turn did not finish on its first process: %+v", s.Entries)
	}
	if l := launchLines(t, launches); len(l) != 1 {
		t.Fatalf("launches %v, want no relaunch during the turn", l)
	}

	dispatcherTurn(t, d, "and now the Vogons")
	l := launchLines(t, launches)
	if len(l) != 2 || flagValue(l[1], "--model") != "heart-of-gold" || flagValue(l[1], "--resume") != d.Snapshot().Meta.ID {
		t.Fatalf("launches %v, want a resumed relaunch on heart-of-gold", l)
	}
}

func TestDispatcherProvider(t *testing.T) {
	for _, provider := range []string{"codex", "gemini"} {
		t.Run(provider, func(t *testing.T) {
			t.Setenv("SWITCHBOARD_FAKE", provider)
			record := filepath.Join(t.TempDir(), "launch")
			t.Setenv("SWITCHBOARD_FAKE_ARGS", record)
			self, _ := os.Executable()
			bins := map[string]string{"claude": self, provider: self}
			path := filepath.Join(t.TempDir(), "state.json")
			h := testHub(t, bins, path)
			t.Cleanup(h.StopAll)
			h.mcp = &mcpServer{hub: h, base: "http://magrathea/mcp/"}
			h.SetDispatcherModel("heart-of-gold")
			before := h.Dispatcher.meta()
			h.UpdateSettings(func(s *Settings) { s.DispatcherProvider = provider })
			if m := h.Dispatcher.meta(); m.Provider != provider || m.ID == before.ID || m.Model != "" {
				t.Fatalf("dispatcher failed to switch: %+v", m)
			}
			h.SetDispatcherModel("deep-thought")
			restored := testHub(t, bins, path)
			if err := restored.pickDispatcher(); err != nil {
				t.Fatal(err)
			}
			if m := restored.Dispatcher.meta(); m.Provider != provider || m.Model != "deep-thought" || restored.Settings().Provider != "" {
				t.Fatalf("unexpected dispatcher after restart: %+v", m)
			}
			dispatcherTurn(t, h.Dispatcher, "Find Arthur’s session")
			if !strings.Contains(strings.Join(launchLines(t, record), "\n"), provider+" dispatcher tools") {
				t.Fatal("missing dispatcher instructions or MCP server")
			}
			h.UpdateSettings(func(s *Settings) { s.DispatcherProvider = "" })
			if m := h.Dispatcher.meta(); providerOf(m) != "claude" || m.Thread != "" || m.Launched || m.Model != "" {
				t.Fatalf("automatic did not reset the conversation: %+v", m)
			}
		})
	}
}

func TestMissingProvider(t *testing.T) {
	self, _ := os.Executable()
	h := testHub(t, map[string]string{"claude": self, "gemini": filepath.Join(t.TempDir(), "vogon")}, "")
	h.UpdateSettings(func(s *Settings) { s.DispatcherProvider = "gemini" })
	if err := h.pickDispatcher(); err == nil || !strings.Contains(err.Error(), "Gemini is not installed") {
		t.Fatalf("missing Gemini: %v", err)
	}
	if w := h.dispatcherWarning(); !strings.Contains(w, "Gemini is not installed") {
		t.Fatal(w)
	}
}

func TestDeferredProvider(t *testing.T) {
	h, _ := fakeDispatcherHub(t)
	d := h.Dispatcher
	go d.Send("Find my towel")
	ask := waitFor(t, d, "permission", func(s Snapshot) bool { return s.State == NeedsYou }).Pending[0]
	h.UpdateSettings(func(s *Settings) { s.DispatcherProvider = "codex" })
	if !d.running() || providerOf(d.meta()) != "claude" {
		t.Fatal("switched during permission request")
	}
	d.Answer(ask.ReqID, true, false, nil)
	waitFor(t, d, "switch", func(s Snapshot) bool { return s.State == Done && s.Meta.Provider == "codex" })
}
