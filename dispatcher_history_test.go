package main

import (
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"slices"
	"testing"
)

const codexQuestion = `{"type":"event_msg","payload":{"type":"item_completed","item":{"type":"UserMessage","id":"u0","content":[{"type":"text","text":"Don't panic"}]}}}` + "\n"
const codexAnswer = `{"type":"event_msg","payload":{"type":"item_completed","item":{"type":"AgentMessage","id":"m0","content":"I am not panicking."}}}` + "\n"

func savedCodexDispatcher(t *testing.T, rollout string) (*Hub, string) {
	t.Helper()
	dir := t.TempDir()
	home := filepath.Join(dir, "account")
	t.Setenv("CODEX_HOME", t.TempDir())
	t.Setenv("SWITCHBOARD_FAKE", "codex")
	record := filepath.Join(dir, "launches")
	t.Setenv("SWITCHBOARD_FAKE_ARGS", record)
	if rollout != "" {
		folder := filepath.Join(home, "sessions", "2026", "12", "31")
		if err := os.MkdirAll(folder, 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(folder, "rollout-test-th1.jsonl"), []byte(rollout), 0600); err != nil {
			t.Fatal(err)
		}
	}
	state := saved{
		Settings:   Settings{DispatcherProvider: "codex", DispatcherAccount: "arthur", Accounts: []Account{{Name: "arthur", Env: map[string]string{"CODEX_HOME": home}}}},
		Dispatcher: &Meta{ID: "marvin", Title: "Dispatcher", Provider: "codex", Account: "arthur", Thread: "th1", Launched: true, Cwd: dir, Mode: "default"},
	}
	path := filepath.Join(dir, "state.json")
	b, err := json.Marshal(state)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, b, 0600); err != nil {
		t.Fatal(err)
	}
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	h := testHub(t, map[string]string{"codex": self}, path)
	h.mcp = &mcpServer{hub: h, base: "http://magrathea/mcp/"}
	t.Cleanup(h.StopAll)
	return h, record
}

func TestDispatcherHistory(t *testing.T) {
	for _, tc := range []struct {
		name, rollout string
		before        int
	}{
		{"complete", codexQuestion + codexAnswer, 2},
		{"partial", codexQuestion + `{"type":`, 1},
		{"missing", "", 0},
		{"unreadable", "invalid JSON", 0},
		{"send immediately", codexQuestion + codexAnswer, -1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			h, record := savedCodexDispatcher(t, tc.rollout)
			d := h.Dispatcher
			if tc.before >= 0 {
				h.loading.Wait()
				s := d.Snapshot()
				if len(s.Entries) != tc.before || s.State != Ended || s.Activity != "" || d.running() || len(launchLines(t, record)) != 0 {
					t.Fatalf("before send: %v %q entries %+v launches %v", s.State, s.Activity, s.Entries, launchLines(t, record))
				}
				if tc.before > 0 && !slices.Equal(userTexts(s), []string{"Don't panic"}) {
					t.Fatalf("startup messages %v", userTexts(s))
				}
				if tc.before == 2 && s.Latest.Text != "I am not panicking." {
					t.Fatalf("dispatcher preview %+v", s.Latest)
				}
			}
			dispatcherTurn(t, d, "Where is my towel?")
			h.loading.Wait()
			s := d.Snapshot()
			if s.Cleared == 0 || len(s.Entries) != 5 ||
				s.Entries[0].Text != "Don't panic" || s.Entries[1].Text != "I am not panicking." ||
				s.Entries[2].Text != "Where is my towel?" || s.Entries[3].Kind != EntryTool ||
				s.Entries[4].Text != "decision accept" {
				t.Fatalf("after resume: %+v", s.Entries)
			}
		})
	}
}

func TestLatePreview(t *testing.T) {
	for _, change := range []string{"id", "thread", "account", "home", "provider", "host", "clear", "send", "resumed", "unchanged"} {
		t.Run(change, func(t *testing.T) {
			h, _ := savedCodexDispatcher(t, "")
			h.loading.Wait()
			d := h.Dispatcher
			m, p := d.meta(), d.codexPreview
			rollout, writer := io.Pipe()
			defer writer.Close()
			done := make(chan struct{})
			go func() {
				defer close(done)
				defer rollout.Close()
				d.loadCodexPreview(p, m, rollout)
			}()
			if _, err := io.WriteString(writer, codexQuestion+codexAnswer); err != nil {
				t.Fatal(err)
			}
			d.mu.Lock()
			d.State, d.Activity = Done, "idle"
			switch change {
			case "id":
				d.Meta.ID = "zaphod"
			case "thread":
				d.Meta.Thread = "deep-thought"
			case "account":
				d.Meta.Account = "ford"
			case "provider":
				d.Meta.Provider = ""
			case "host":
				d.Meta.Host = "magrathea"
			case "clear":
				d.ClearConversation()
			case "send":
				d.AddUser("Where is my towel?", nil)
				d.AddUser("Ask Ford", nil)
			}
			d.mu.Unlock()
			if change == "resumed" {
				dispatcherTurn(t, d, "Where is my towel?")
			}
			if change == "home" {
				h.mu.Lock()
				h.settings.Accounts[0].Env = map[string]string{"CODEX_HOME": t.TempDir()}
				h.mu.Unlock()
			}
			writer.Close()
			<-done
			s := d.Snapshot()
			switch change {
			case "resumed":
				if !slices.Equal(userTexts(s), []string{"Don't panic", "Where is my towel?"}) {
					t.Fatalf("late read after resume: %+v", s.Entries)
				}
			case "unchanged":
				if len(s.Entries) != 2 || s.State != Done || s.Activity != "idle" {
					t.Fatalf("restored %v %q %+v", s.State, s.Activity, s.Entries)
				}
			case "send":
				if len(s.Entries) != 2 {
					t.Fatalf("late preview changed pending messages: %+v", s.Entries)
				}
				dispatcherTurn(t, d, "Try the Heart of Gold")
				if got := userTexts(d.Snapshot()); !slices.Equal(got, []string{"Don't panic", "Where is my towel?", "Ask Ford", "Try the Heart of Gold"}) {
					t.Fatal(got)
				}
			default:
				if len(s.Entries) != 0 {
					t.Fatalf("stale history: %+v", s.Entries)
				}
			}
		})
	}
}

func TestEmptyResume(t *testing.T) {
	for _, hasTurns := range []bool{false, true} {
		h, _ := savedCodexDispatcher(t, codexQuestion+codexAnswer)
		h.loading.Wait()
		d := h.Dispatcher
		d.mu.Lock()
		d.AddUser("Where is my towel?", nil)
		d.AddUser("Ask Ford", nil)
		if restore := d.StashCodex(hasTurns); restore != nil {
			restore()
		}
		d.mu.Unlock()
		s := d.Snapshot()
		if len(s.Entries) != 4 || s.Entries[1].Text != "I am not panicking." || !slices.Equal(userTexts(s), []string{"Don't panic", "Where is my towel?", "Ask Ford"}) {
			t.Fatalf("hasTurns=%t: %+v", hasTurns, s.Entries)
		}
	}
}
