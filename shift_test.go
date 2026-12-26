package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"

	"switchboard/repo"
)

func TestDismissedNotesNoLock(t *testing.T) {
	h, zaphod, dir := driveSession(t, "Zaphod")
	mustAnnotate(t, zaphod, noteArgs("path", drivePath, "start", 10.0, "note", minutesWhy))
	zaphod.DismissNote(onlyNote(t, zaphod).ID)
	c := computeChanges("", dir, zaphod.Snapshot().Meta.Checkpoints, repo.ChangeLimits, repo.Known{})

	real, err := exec.LookPath("git")
	if err != nil {
		t.Fatal(err)
	}
	bin, mark := t.TempDir(), filepath.Join(t.TempDir(), "in-git")
	script := "#!/bin/sh\ntouch '" + mark + "'\nsleep 0.3\n'" + real + "' \"$@\"\ns=$?\nrm -f '" + mark + "'\nexit $s\n"
	if err := os.WriteFile(filepath.Join(bin, "git"), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	inGit := func() bool { _, err := os.Stat(mark); return err == nil }

	done := make(chan struct{})
	go func() {
		h.settleNotes(zaphod, nil, c)
		close(done)
	}()
	sawGit, blocked := false, false
	for running := true; running; {
		select {
		case <-done:
			running = false
		case <-time.After(10 * time.Millisecond):
			if !inGit() {
				continue
			}
			sawGit = true
			if zaphod.mu.TryLock() {
				zaphod.mu.Unlock()
			} else if inGit() {
				blocked = true
			}
		}
	}
	if !sawGit {
		t.Fatal("placing the dismissed note ran no git")
	}
	if blocked {
		t.Fatal("git ran while the session lock was held")
	}
}

func TestPathInDeletedFolder(t *testing.T) {
	_, zaphod, dir := driveSession(t, "Zaphod")
	link := filepath.Join(t.TempDir(), "heart-of-gold")
	if err := os.Symlink(dir, link); err != nil {
		t.Fatal(err)
	}
	if err := os.RemoveAll(filepath.Join(dir, "src")); err != nil {
		t.Fatal(err)
	}
	mustAnnotate(t, zaphod, noteArgs("path", filepath.Join(link, drivePath), "side", "old", "start", 10.0, "note", "The drive moved to Magrathea."))
	if n := onlyNote(t, zaphod); n.Path != drivePath {
		t.Fatalf("path %q", n.Path)
	}
}
