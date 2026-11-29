//go:build !windows

package main

import (
	"errors"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"
)

func alive(pid int) bool {
	return !errors.Is(syscall.Kill(pid, 0), syscall.ESRCH)
}

func readPid(t *testing.T, path string) int {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for time.Now().Before(deadline) {
		if b, err := os.ReadFile(path); err == nil && strings.HasSuffix(string(b), "\n") {
			pid, err := strconv.Atoi(strings.TrimSpace(string(b)))
			if err == nil {
				return pid
			}
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatalf("%s was never written", path)
	return 0
}

func goneWithin(pid int, d time.Duration) bool {
	deadline := time.Now().Add(d)
	for alive(pid) {
		if time.Now().After(deadline) {
			return false
		}
		time.Sleep(20 * time.Millisecond)
	}
	return true
}

func writeFake(t *testing.T, dir, script string) string {
	t.Helper()
	bin := filepath.Join(dir, "claude")
	if err := os.WriteFile(bin, []byte("#!/bin/sh\n"+script), 0o755); err != nil {
		t.Fatal(err)
	}
	return bin
}

func TestQuittingMidTurnEndsTheAgentAndEveryCommandItStartedPromptly(t *testing.T) {
	dir := t.TempDir()
	bin := writeFake(t, dir, "trap '' TERM\n"+
		"sleep 600 &\necho $! > "+dir+"/tool\n"+
		"perl -e 'use POSIX; POSIX::setsid(); $SIG{TERM} = \"IGNORE\"; exec @ARGV' sleep 601 &\necho $! > "+dir+"/detached\n"+
		"echo $$ > "+dir+"/agent\ncat > /dev/null\nwait\n")
	h := newHub(map[string]string{"claude": bin}, "")
	a, err := h.New(Meta{Cwd: dir, Mode: "default"}, false)
	if err != nil {
		t.Fatal(err)
	}
	go a.Send("compute the question to the ultimate answer")
	pids := map[string]int{}
	for _, name := range []string{"agent", "tool", "detached"} {
		pids[name] = readPid(t, filepath.Join(dir, name))
	}
	t.Cleanup(func() {
		for _, pid := range pids {
			_ = syscall.Kill(pid, syscall.SIGKILL)
		}
	})

	start := time.Now()
	h.StopAll()
	if took := time.Since(start); took > 3*time.Second {
		t.Fatalf("StopAll took %s", took)
	}
	for name, pid := range pids {
		if !goneWithin(pid, 200*time.Millisecond) {
			t.Errorf("the %s process %d is still running after quit", name, pid)
		}
	}
}

func TestQuittingEndsAModelProbeThatHasNotAnswered(t *testing.T) {
	dir := t.TempDir()
	bin := writeFake(t, dir, "echo $$ > "+dir+"/probe\nexec sleep 600\n")
	h := newHub(map[string]string{"claude": bin}, "")
	go h.loadClaudeModels()
	probe := readPid(t, filepath.Join(dir, "probe"))
	t.Cleanup(func() { _ = syscall.Kill(probe, syscall.SIGKILL) })

	start := time.Now()
	h.StopAll()
	if took := time.Since(start); took > 3*time.Second {
		t.Fatalf("StopAll took %s", took)
	}
	if !goneWithin(probe, 200*time.Millisecond) {
		t.Fatalf("the model probe %d is still running after quit", probe)
	}
}

func TestQuittingWithNothingRunningIsImmediate(t *testing.T) {
	h := newHub(map[string]string{"claude": "true"}, "")
	start := time.Now()
	h.StopAll()
	if took := time.Since(start); took > 100*time.Millisecond {
		t.Fatalf("StopAll took %s with nothing running", took)
	}
}
