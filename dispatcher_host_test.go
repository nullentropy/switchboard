package main

import (
	"strings"
	"testing"
)

func TestDispPlace(t *testing.T) {
	box := HostConfig{Name: "heart-of-gold", Kind: "docker", Accounts: []Account{{Name: "ford"}}}
	for _, c := range []struct {
		name               string
		in                 Settings
		wantHost, wantAcct string
	}{
		{"kept", Settings{Hosts: []HostConfig{box}, DispatcherHost: "heart-of-gold", DispatcherAccount: "ford"}, "heart-of-gold", "ford"},
		{"host gone", Settings{DispatcherHost: "heart-of-gold", DispatcherAccount: "ford"}, "", ""},
		{"acct gone", Settings{Hosts: []HostConfig{box}, DispatcherHost: "heart-of-gold", DispatcherAccount: "arthur"}, "heart-of-gold", ""},
		{"local acct", Settings{Accounts: []Account{{Name: "arthur"}}, Hosts: []HostConfig{box}, DispatcherAccount: "arthur"}, "", "arthur"},
		{"wrong side", Settings{Hosts: []HostConfig{box}, DispatcherAccount: "ford"}, "", ""},
	} {
		s := c.in
		fixDispatcherPlace(&s)
		if s.DispatcherHost != c.wantHost || s.DispatcherAccount != c.wantAcct {
			t.Errorf("%s: got %q/%q, want %q/%q", c.name, s.DispatcherHost, s.DispatcherAccount, c.wantHost, c.wantAcct)
		}
	}
}

func TestDispWarn(t *testing.T) {
	if w := dispatcherWarning("heart-of-gold", true, true, []string{"claude"}, "linux"); w != "" {
		t.Errorf("host with agent: %q", w)
	}
	if w := dispatcherWarning("", true, true, nil, "darwin"); !strings.Contains(w, "Settings > Hosts") {
		t.Errorf("local none: %q", w)
	}
	if w := dispatcherWarning("heart-of-gold", false, false, nil, ""); !strings.Contains(w, "heart-of-gold, which is unreachable") {
		t.Errorf("offline: %q", w)
	}
	if w := dispatcherWarning("heart-of-gold", true, false, nil, ""); w != "" {
		t.Errorf("unchecked: %q", w)
	}
	w := dispatcherWarning("heart-of-gold", true, true, nil, "linux")
	if !strings.Contains(w, "installed on heart-of-gold") || !strings.Contains(w, "curl -fsSL https://claude.ai/install.sh") || strings.Contains(w, "brew") {
		t.Errorf("host none: %q", w)
	}
}
