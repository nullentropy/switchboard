package main

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func costOf(c float64) *float64 { return &c }

func busyOn(t *testing.T, h *Hub, title, cwd string) *Agent {
	t.Helper()
	a := wallSession(t, h, Meta{Title: title, Cwd: cwd, Repo: repoRoot(cwd)})
	a.State = Working
	return a
}

func TestTheDispatcherWaitsForASlotPastTheSessionCapAndStartsWhenOneFrees(t *testing.T) {
	h, m, known := guardHub(t)
	h.settings.SessionCap = 2
	ford := busyOn(t, h, "Ford", known)
	busyOn(t, h, "Zaphod", known)

	out, err := m.call("start_session", map[string]any{"folder": known, "prompt": "Find the Restaurant at the End of the Universe", "title": "Arthur"})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out, "Queued") || !strings.Contains(out, "2 of 2") {
		t.Fatalf("start_session past the cap said %q", out)
	}
	arthur := h.Agents()[2]
	if s := arthur.Snapshot(); !s.Meta.Held || s.State != Stopped || s.Meta.Brief == "" {
		t.Fatalf("the session past the cap is held %v in %s with brief %q", s.Meta.Held, s.State, s.Meta.Brief)
	}
	if text, _ := statusLine(arthur.Snapshot()); !strings.Contains(text, "slot") {
		t.Fatalf("the held tile says %q", text)
	}

	ford.mu.Lock()
	ford.State = Ready
	ford.mu.Unlock()
	ford.changed()
	s := waitFor(t, arthur, "the held session to start", func(s Snapshot) bool { return !s.Meta.Held && s.State != Stopped })
	if len(s.Entries) == 0 || s.Entries[0].Text != "Find the Restaurant at the End of the Universe" {
		t.Fatalf("the released session started with %+v", s.Entries)
	}
}

func TestSessionsYouStartYourselfAreNotHeldByTheCap(t *testing.T) {
	h, _, known := guardHub(t)
	h.settings.SessionCap = 1
	busyOn(t, h, "Ford", known)
	a, err := h.New(Meta{Title: "Arthur", Cwd: known, Mode: "default"}, false)
	if err != nil {
		t.Fatal(err)
	}
	go a.Send("Put the kettle on")
	waitFor(t, a, "your own session to start", func(s Snapshot) bool { return s.State != Stopped })
}

func TestTheDefaultSessionCapIsSixAndNoCapTurnsItOff(t *testing.T) {
	if got := (Settings{}).sessionCap(); got != 6 {
		t.Fatalf("default cap %d", got)
	}
	if got := (Settings{SessionCap: 3}).sessionCap(); got != 3 {
		t.Fatalf("cap 3 reads as %d", got)
	}
	if got := (Settings{NoSessionCap: true, SessionCap: 3}).sessionCap(); got != 0 {
		t.Fatalf("no cap reads as %d", got)
	}
}

func TestAGoalAtItsDollarCapRefusesTheDispatcherButNotYou(t *testing.T) {
	h, m, known := guardHub(t)
	h.settings.GoalCapUSD = 5
	trillian := wallSession(t, h, Meta{Title: "Trillian", Cwd: known, Goal: "Find the Question", Cost: costOf(5.25), Parent: "dispatcher"})
	wallSession(t, h, Meta{Provider: "codex", Title: "Eddie", Cwd: known, Goal: "Find the Question", Launched: true})

	if _, err := m.call("start_session", map[string]any{"folder": known, "prompt": "Ask Deep Thought", "goal": "Find the Question"}); err == nil || !strings.Contains(err.Error(), "$5.00") {
		t.Fatalf("start_session in a capped goal: %v", err)
	}
	if len(h.Agents()) != 2 {
		t.Fatal("a session started in a goal over its cap")
	}
	if _, err := m.call("send_message", map[string]any{"session": "Trillian", "text": "Keep going"}); err == nil || !strings.Contains(err.Error(), "cap") {
		t.Fatalf("send_message in a capped goal: %v", err)
	}

	trillian.SendFrom("Queued before the cap", "dispatcher")
	if s := trillian.Snapshot(); s.State != Stopped || len(s.Queued) != 1 {
		t.Fatalf("a dispatcher turn started in a capped goal: %s, %d queued", s.State, len(s.Queued))
	}
	go trillian.Send("I'll pay for this one")
	waitFor(t, trillian, "your turn to start", func(s Snapshot) bool { return s.State != Stopped })

	capped, why := h.goalCapped("Find the Question")
	if !capped || !strings.Contains(why, "Eddie") && !strings.Contains(why, "1 session") {
		t.Fatalf("goalCapped %v %q, want it to say the codex session's cost is not counted", capped, why)
	}
}

func writePolicy(t *testing.T, repo, body string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(repo, ".switchboard.json"), []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestARepoPolicyOnlyTightensYourCapsAndModes(t *testing.T) {
	repo := testRepo(t)
	h := newHub(map[string]string{}, "")
	h.settings.SessionCap, h.settings.GoalCapUSD = 2, 20
	wallSession(t, h, Meta{Title: "Slartibartfast", Cwd: repo, Repo: repoRoot(repo), Goal: "Build Earth"})

	writePolicy(t, repo, `{"allowedModes": ["default", "plan"], "maxSessions": 10, "goalCapUSD": 5}`)
	if got := h.goalCap("Build Earth"); got != 5 {
		t.Fatalf("goal cap with a $5 policy and your $20: %v", got)
	}
	if got := h.repoCap(repoRoot(repo)); got != 10 {
		t.Fatalf("repo cap %d", got)
	}
	if err := h.checkPolicyMode(repo, "acceptEdits"); err == nil || !strings.Contains(err.Error(), ".switchboard.json") {
		t.Fatalf("acceptEdits under a policy that allows default and plan: %v", err)
	}
	if err := h.checkPolicyMode(repo, "plan"); err != nil {
		t.Fatal(err)
	}
	if got := h.policyMode(repo, "auto"); got != "default" {
		t.Fatalf("your auto default under the policy became %q", got)
	}

	writePolicy(t, repo, `{"goalCapUSD": 50}`)
	if got := h.goalCap("Build Earth"); got != 20 {
		t.Fatalf("a $50 policy loosened your $20 cap to %v", got)
	}
	h.settings.GoalCapUSD = 0
	if got := h.goalCap("Build Earth"); got != 50 {
		t.Fatalf("with no cap of your own the policy's $50 reads as %v", got)
	}

	writePolicy(t, repo, `{"allowedModes": ["bypassPermissions"]`)
	if err := h.checkPolicyMode(repo, "default"); err == nil || !strings.Contains(err.Error(), ".switchboard.json") {
		t.Fatalf("a broken policy file: %v", err)
	}
}

func TestTheDispatcherIsHeldByARepoPolicyCapAndRefusedAModeItForbids(t *testing.T) {
	h, m, _ := guardHub(t)
	repo := testRepo(t)
	h.settings.LastCwd = repo
	t.Setenv("HOME", t.TempDir())
	writePolicy(t, repo, `{"allowedModes": ["default", "plan"], "maxSessions": 1}`)
	busyOn(t, h, "Ford", repo)

	if _, err := m.call("start_session", map[string]any{"folder": repo, "prompt": "Make tea", "permission_mode": "acceptEdits"}); err == nil || !strings.Contains(err.Error(), "acceptEdits") {
		t.Fatalf("a mode the policy forbids: %v", err)
	}
	out, err := m.call("start_session", map[string]any{"folder": repo, "prompt": "Make tea"})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out, "Queued") || !strings.Contains(out, ".switchboard.json") {
		t.Fatalf("start_session past the policy cap said %q", out)
	}
}

func TestYourOwnNewSessionIsRefusedAModeTheRepoPolicyForbids(t *testing.T) {
	repo := testRepo(t)
	writePolicy(t, repo, `{"allowedModes": ["plan"]}`)
	h := newHub(map[string]string{}, "")
	if _, err := h.New(Meta{Title: "Vogon", Cwd: repo, Mode: "acceptEdits"}, false); err == nil {
		t.Fatal("a forbidden mode started a session")
	}
	if len(h.Agents()) != 0 {
		t.Fatal("the refused session is on the wall")
	}
}

func TestTheAgentsTabHasTheSessionCapAndGoalCapAndSaysUnknownCostsAreNotCapped(t *testing.T) {
	r := newOpenRig(t, 0, 0)
	r.do(r.v.openSettings)
	texts := settingsTexts(r)["Agents"]
	for _, want := range []string{"Running sessions", "Goal spend cap", "No cap", "6"} {
		if !slices.Contains(texts, want) {
			t.Errorf("%q is not on the Agents tab: %q", want, texts)
		}
	}
	if !slices.ContainsFunc(texts, func(s string) bool { return strings.Contains(s, "Codex and Gemini") }) {
		t.Errorf("the Agents tab does not say which costs the cap cannot count: %q", texts)
	}
}

func TestPickingAModeTheRepoPolicyForbidsSaysWhyAndKeepsTheMenuOnTheCurrentMode(t *testing.T) {
	repo := testRepo(t)
	writePolicy(t, repo, `{"allowedModes": ["default", "plan"]}`)
	r := newOpenRig(t, 0, 0)
	marvin := r.others[0]
	marvin.hub = r.v.hub
	marvin.mu.Lock()
	marvin.Meta.Cwd, marvin.Meta.Mode = repo, "default"
	marvin.mu.Unlock()

	r.do(func() { r.v.focus.pickMode("acceptEdits") })
	r.until(t, "the session view says the policy refused the mode", func() bool {
		return strings.Contains(r.v.focus.note.Prop("text").(string), ".switchboard.json")
	})
	var note string
	var selected int
	r.do(func() {
		note = r.v.focus.note.Prop("text").(string)
		selected, _ = r.v.focus.modeSel.Prop("selected").(int)
	})
	if !strings.Contains(note, "acceptEdits") || !strings.Contains(note, "default, plan") {
		t.Fatalf("the notice says %q", note)
	}
	if selected != indexOf(modes, "default") {
		t.Fatalf("the mode menu shows %s after the refusal", modes[selected])
	}
	if m := marvin.Snapshot().Meta.Mode; m != "default" {
		t.Fatalf("the session switched to %s", m)
	}

	r.do(func() { r.v.focus.pickMode("plan") })
	waitFor(t, marvin, "an allowed mode to apply", func(s Snapshot) bool { return s.Meta.Mode == "plan" })
	r.do(func() { note = r.v.focus.note.Prop("text").(string) })
	if note != "" {
		t.Fatalf("the notice stayed after an allowed mode: %q", note)
	}
}
