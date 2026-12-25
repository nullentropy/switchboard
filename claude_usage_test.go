package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
)

const fakeClaudeUsage = `#!/bin/sh
case "$CLAUDE_CONFIG_DIR" in
  *magrathea*|"") account='{"email":"Arthur.Dent@heart-of-gold.example","organization":"Sirius Cybernetics"}'
    usage='{"rate_limits_available":true,"rate_limits":{"five_hour":{"utilization":42,"utilization_precise":41.96,"resets_at":"2042-12-03T02:39:59.827158+00:00"},"seven_day":{"utilization":7,"resets_at":"2042-12-09T19:59:59+00:00"}}}' ;;
  *vogon*) account='null'
    usage='{"rate_limits_available":false,"rate_limits":null}' ;;
  *) account='{"email":"ford@guide.example","organization":"Megadodo"}'
    usage='{"rate_limits_available":true,"rate_limits":{"five_hour":{"utilization":54,"resets_at":"2042-12-03T02:00:00Z"},"seven_day":null}}' ;;
esac
while read -r line; do
  case "$line" in
    *'"request_id":"usage-init"'*) echo '{"type":"control_response","response":{"subtype":"success","request_id":"usage-init","response":{"account":'"$account"'}}}' ;;
    *'"request_id":"usage"'*) echo '{"type":"control_response","response":{"subtype":"success","request_id":"usage","response":'"$usage"'}}' ;;
  esac
done
`

func guideClaude(t *testing.T) *Hub {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("the fake claude is a sh script")
	}
	t.Setenv("CLAUDE_CONFIG_DIR", "")
	fake := filepath.Join(t.TempDir(), "claude")
	if err := os.WriteFile(fake, []byte(fakeClaudeUsage), 0o755); err != nil {
		t.Fatal(err)
	}
	return testHub(t, map[string]string{"claude": fake}, "")
}

func listedAccount(t *testing.T, h *Hub, name string) map[string]any {
	t.Helper()
	accounts, _ := h.hostRows()[0]["accounts"].([]map[string]any)
	for _, a := range accounts {
		if a["name"] == name {
			return a
		}
	}
	t.Fatalf("no account %s in %v", name, accounts)
	return nil
}

func TestUsageReadForEveryAccount(t *testing.T) {
	h := guideClaude(t)
	h.UpdateSettings(func(s *Settings) {
		s.Accounts = []Account{
			{Name: "arthur", Env: map[string]string{"CLAUDE_CONFIG_DIR": "/tmp/magrathea"}},
			{Name: "prostetnic", Env: map[string]string{"CLAUDE_CONFIG_DIR": "/tmp/vogon"}},
		}
	})
	h.readClaudeLimits("")

	arthur := listedAccount(t, h, "arthur")
	usage, _ := arthur["usage"].(map[string]any)["claude"].(map[string]any)
	if usage["five_hour_used_percent"] != 42.0 || usage["weekly_used_percent"] != 7.0 || usage["read"] == nil {
		t.Fatalf("arthur's usage %v", usage)
	}
	if usage["weekly_resets"] != time.Date(2042, 12, 9, 19, 59, 59, 0, time.UTC).Local().Format(time.RFC3339) {
		t.Fatalf("arthur's weekly reset %v", usage["weekly_resets"])
	}
	login, _ := arthur["claude_login"].(map[string]any)
	if login["organization"] != "Sirius Cybernetics" || login["id"] == "" {
		t.Fatalf("arthur's login %v", login)
	}
	if def := listedAccount(t, h, "default")["claude_login"].(map[string]any); def["id"] != login["id"] {
		t.Fatalf("the default account and arthur share a login but show %v and %v", def, login)
	}
	for _, v := range []any{login, arthur["usage"]} {
		b, _ := json.Marshal(v)
		if s := strings.ToLower(string(b)); strings.Contains(s, "arthur.dent") {
			t.Fatalf("the email shows in list_hosts: %s", s)
		}
	}

	vogon := listedAccount(t, h, "prostetnic")
	if vogon["claude_login"] != "not signed in" {
		t.Fatalf("a signed-out account's login %v", vogon["claude_login"])
	}
	why, _ := vogon["usage"].(map[string]any)["claude"].(map[string]any)["unknown"].(string)
	if !strings.Contains(why, "not signed in") {
		t.Fatalf("a signed-out account's usage %v", vogon["usage"])
	}
}

func TestAddingAnAccountReadsItsUsage(t *testing.T) {
	h := guideClaude(t)
	h.usage.watching.Store(true)
	h.UpdateSettings(func(s *Settings) {
		s.Accounts = []Account{{Name: "ford", Env: map[string]string{"CLAUDE_CONFIG_DIR": "/tmp/betelgeuse"}}}
	})
	key := accountKey(Meta{Provider: "claude", Account: "ford"})
	deadline := time.Now().Add(10 * time.Second)
	for {
		if l, ok := h.Limits()[key]; ok && l.HasFive && l.Five == 54 && !l.HasWeek {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("ford's usage was not read after the account was added: %+v", h.Limits())
		}
		time.Sleep(20 * time.Millisecond)
	}
}

func TestFailedReadKeepsReading(t *testing.T) {
	h := testHub(t, nil, "")
	key := accountKey(Meta{Provider: "claude", Account: "marvin"})
	h.UpdateSettings(func(s *Settings) {
		s.Accounts = []Account{{Name: "marvin", Env: map[string]string{"CLAUDE_CONFIG_DIR": "/tmp/paranoid"}}}
	})
	h.setLimits(key, func(l *Limits) { l.Five, l.HasFive = 99, true })
	h.applyClaudeUsage(key,
		[]byte(`{"type":"control_response","response":{"subtype":"success","request_id":"usage-init","response":{"account":{"email":"marvin@heart-of-gold.example","organization":"Sirius Cybernetics"}}}}`),
		[]byte(`{"type":"control_response","response":{"subtype":"error","request_id":"usage","error":"read failed: Bearer sk-ant-oat01-brainthesizeofaplanet"}}`))
	usage, _ := listedAccount(t, h, "marvin")["usage"].(map[string]any)["claude"].(map[string]any)
	why, _ := usage["last_read_failed"].(string)
	if usage["five_hour_used_percent"] != 99.0 || why == "" {
		t.Fatalf("after a failed read %v", usage)
	}
	if strings.Contains(why, "sk-ant") || strings.Contains(why, "brainthesize") {
		t.Fatalf("the reason shows a token: %s", why)
	}
	h.setLimits(key, func(l *Limits) { l.Five = 12 })
	if usage, _ := listedAccount(t, h, "marvin")["usage"].(map[string]any)["claude"].(map[string]any); usage["last_read_failed"] != nil {
		t.Fatalf("a later reading still shows the old failure: %v", usage)
	}
}

func TestUsageReadAtNextReset(t *testing.T) {
	h := testHub(t, nil, "")
	h.usage.watching.Store(true)
	t.Cleanup(func() {
		h.mu.Lock()
		if h.usage.reset != nil {
			h.usage.reset.Stop()
		}
		h.mu.Unlock()
	})
	now := time.Now()
	h.setLimits("claude", func(l *Limits) {
		l.Five, l.HasFive, l.FiveResets = 80, true, now.Add(time.Hour)
		l.Week, l.HasWeek, l.WeekResets = 30, true, now.Add(48*time.Hour)
	})
	h.setLimits("codex", func(l *Limits) { l.Five, l.HasFive, l.FiveResets = 10, true, now.Add(time.Minute) })
	h.mu.Lock()
	at, armed := h.usage.resetAt, h.usage.reset != nil
	h.mu.Unlock()
	if !armed || !at.Equal(now.Add(time.Hour)) {
		t.Fatalf("the next read is set for %v (armed %v), want the five-hour reset at %v", at, armed, now.Add(time.Hour))
	}
	h.setLimits("claude", func(l *Limits) { l.FiveResets, l.WeekResets = now.Add(-time.Hour), time.Time{} })
	h.mu.Lock()
	at, armed = h.usage.resetAt, h.usage.reset != nil
	h.mu.Unlock()
	if armed || !at.IsZero() {
		t.Fatalf("a read is still set for %v after every reset passed", at)
	}
}
