package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"switchboard/repo"
)

const towelLine = "always know where your towel is"

func towelClaim() map[string]*repo.Lines {
	return map[string]*repo.Lines{"towel.go": {Added: map[string]bool{towelLine: true}, Removed: map[string]bool{}}}
}

func claimsTowel(h *Hub, id string) bool {
	h.loading.Wait()
	a := h.agentByID(id)
	if a == nil {
		return false
	}
	l := a.lineClaims().Files["/galaxy/towel.go"]
	return l != nil && l.Added[towelLine]
}

func TestUnreadableStateIsKept(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "state.json")
	junk := `{"settings": {"theme": "Vogon"`
	if err := os.WriteFile(path, []byte(junk), 0o600); err != nil {
		t.Fatal(err)
	}
	h := testHub(t, nil, path)
	h.save()
	entries, _ := os.ReadDir(dir)
	for _, e := range entries {
		if b, _ := os.ReadFile(filepath.Join(dir, e.Name())); string(b) == junk {
			return
		}
	}
	t.Fatal("a state file that could not be read was overwritten")
}

func TestShellClaimsStayOutOfState(t *testing.T) {
	path := filepath.Join(t.TempDir(), "state.json")
	h := testHub(t, map[string]string{}, path)
	ford := wallSession(t, h, Meta{Title: "Ford", Cwd: "/galaxy", Repo: "/galaxy"})
	ford.claimShell(towelClaim())
	h.save()
	if b, _ := os.ReadFile(path); strings.Contains(string(b), towelLine) {
		t.Fatal("state.json holds the text of a line a shell command changed")
	}
	if !claimsTowel(testHub(t, map[string]string{}, path), ford.Meta.ID) {
		t.Fatal("the claimed line is gone after a restart")
	}
}

func TestStateFallsBackToBackup(t *testing.T) {
	path := filepath.Join(t.TempDir(), "state.json")
	h := testHub(t, map[string]string{}, path)
	wallSession(t, h, Meta{Title: "Marvin", Cwd: t.TempDir()})
	h.save()
	h.save()
	if err := os.WriteFile(path, []byte("{"), 0o600); err != nil {
		t.Fatal(err)
	}
	again := testHub(t, map[string]string{}, path)
	if list := again.Agents(); len(list) != 1 || list[0].meta().Title != "Marvin" {
		t.Fatalf("the backup was not used: %d sessions", len(list))
	}
	if note := again.takeStateNote(); !strings.Contains(note, "backup") || !strings.Contains(note, "unreadable-") {
		t.Fatalf("the user is told %q", note)
	}
	if again.firstRun.Load() {
		t.Fatal("an unreadable state file was taken for a first run")
	}
}

func TestOldShellClaimsMoveOut(t *testing.T) {
	path := filepath.Join(t.TempDir(), "state.json")
	old := `{"settings":{},"sessions":[{"id":"ford","title":"Ford","cwd":"/galaxy","repo":"/galaxy","mode":"default",` +
		`"created":"2026-01-01T00:00:00Z","launched":false,"shell":{"/galaxy/towel.go":{"added":{"` + towelLine + `":true}}}}]}`
	if err := os.WriteFile(path, []byte(old), 0o600); err != nil {
		t.Fatal(err)
	}
	h := testHub(t, map[string]string{}, path)
	if !claimsTowel(h, "ford") {
		t.Fatal("claims saved inside state.json were dropped")
	}
	h.save()
	if b, _ := os.ReadFile(path); strings.Contains(string(b), towelLine) {
		t.Fatal("the save still writes claimed lines into state.json")
	}
	if !claimsTowel(testHub(t, map[string]string{}, path), "ford") {
		t.Fatal("the moved claims are gone after a second restart")
	}
}

func TestForget(t *testing.T) {
	for _, leave := range []string{"remove", "archive"} {
		h := testHub(t, nil, "")
		a := wallSession(t, h, Meta{Title: "Marvin", Cwd: t.TempDir()})
		h.pickSprite(a, time.Now(), Settings{})
		holdChanges(a, &changeState{have: true})
		h.changesSoon(a)
		h.SetDraft(a, Draft{Text: "Life? Don't talk to me about life."})
		h.scripts.mu.Lock()
		h.scripts.states[a], h.scripts.dirty[a] = Done, true
		h.scripts.mu.Unlock()
		if leave == "remove" {
			h.remove(a, false)
		} else {
			h.archive(a)
		}
		h.mu.Lock()
		_, draft := h.drafts[a]
		h.mu.Unlock()
		h.sprites.mu.Lock()
		_, sprite := h.sprites.of[a]
		h.sprites.mu.Unlock()
		h.changes.mu.Lock()
		_, changes := h.changes.of[a]
		_, timer := h.changes.timers[a]
		h.changes.mu.Unlock()
		h.scripts.mu.Lock()
		_, state := h.scripts.states[a]
		_, dirty := h.scripts.dirty[a]
		h.scripts.mu.Unlock()
		if draft || sprite || changes || timer || state || dirty {
			t.Errorf("after %s the hub still holds the session: draft %v, sprite %v, changes %v, change timer %v, script state %v, script badge %v",
				leave, draft, sprite, changes, timer, state, dirty)
		}
	}
}
