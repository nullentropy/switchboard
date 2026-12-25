//go:build !windows

package main

import (
	"os"
	"path/filepath"
	"testing"

	"switchboard/host"
)

func TestBinForUsesAccountPath(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	local := filepath.Join(home, ".local", "bin")
	if err := os.MkdirAll(local, 0o755); err != nil {
		t.Fatal(err)
	}
	writeFake(t, local, "exit 0\n")
	own := t.TempDir()
	writeFake(t, own, "exit 0\n")
	hosts.put(&switchHost{name: "magrathea", st: host.Connected})
	t.Cleanup(func() { hosts.drop("magrathea") })
	h := testHub(t, nil, "")
	if got := h.binFor("magrathea", []string{"PATH=" + own + ":/usr/bin:/bin"}, "claude"); got != "claude" {
		t.Fatalf("an account whose PATH has its own claude launches %q", got)
	}
	if got, want := h.binFor("magrathea", []string{"PATH=/usr/bin:/bin"}, "claude"), filepath.Join(local, "claude"); got != want {
		t.Fatalf("with claude only in ~/.local/bin it launches %q, want %q", got, want)
	}
}
