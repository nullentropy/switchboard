package main

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"switchboard/host"
	"switchboard/repo"
)

func TestShellStage(t *testing.T) {
	dir, _ := filepath.EvalSymlinks(t.TempDir())
	sh := func(script string) string {
		t.Helper()
		out, err := host.Output(context.Background(), &host.Local{}, host.Cmd{Dir: dir, Argv: []string{"sh", "-c", script}})
		if err != nil {
			t.Fatal(script, err)
		}
		return strings.TrimSpace(string(out))
	}
	write := func(name, text string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(dir, name), []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write("a.txt", "alpha one\n")
	write("b.txt", "beta one\n")
	sh("git init -q -b main . && git config user.email t@t && git config user.name t && git add . && git commit -qm init")

	d := repo.Direct{H: &host.Local{}}
	arthur := &Agent{Meta: Meta{ID: "a", Title: "Arthur", Repo: dir, Cwd: dir}}
	ford := &Agent{Meta: Meta{ID: "f", Title: "Ford", Repo: dir, Cwd: dir}}
	c := &checkout{}
	seq := c.bump()
	_, base, err := d.Snapshot(dir)
	if err != nil {
		t.Fatal(err)
	}
	c.settle(seq, base, time.Time{})

	edit := c.start(arthur, "a1", "python3 - <<'EOF'\np='a.txt'\nEOF")
	test := c.start(ford, "f1", "sed -i '' s/one/two/ b.txt && go test ./...")
	write("a.txt", "alpha two\n")
	write("b.txt", "beta two\n")
	got := map[*Agent]map[string]*repo.Lines{}
	merge := func(m map[*Agent]map[string]*repo.Lines) {
		for a, files := range m {
			if got[a] == nil {
				got[a] = map[string]*repo.Lines{}
			}
			for p, l := range files {
				got[a][p] = l
			}
		}
	}
	merge(c.end(d, edit, dir, func(*Agent, string, map[string]*repo.Lines) repo.Claims { return repo.Claims{} }))
	claimsOf := func(a *Agent) repo.Claims {
		cl := repo.Claims{Name: a.Meta.Title, Files: map[string]*repo.Lines{}}
		for p, l := range got[a] {
			cl.Files[filepath.Join(dir, p)] = l
		}
		return cl
	}
	merge(c.end(d, test, dir, func(_ *Agent, top string, files map[string]*repo.Lines) repo.Claims {
		var taken repo.Claims
		takeClaimed(&taken, "", top, files, claimsOf(arthur).Files)
		return taken
	}))
	if len(got[arthur]) != 1 || got[arthur]["a.txt"] == nil || len(got[ford]) != 1 || got[ford]["b.txt"] == nil {
		t.Fatalf("Arthur got %v, Ford got %v", got[arthur], got[ford])
	}

	stage := func() repo.StageOut {
		t.Helper()
		out, err := d.StageSession(dir, claimsOf(arthur), []repo.Claims{claimsOf(ford)})
		if err != nil {
			t.Fatal(err)
		}
		return out
	}
	if out := stage(); out.Hunks != 1 || sh("git diff --cached --name-only") != "a.txt" {
		t.Fatalf("staged %+v: %q", out, sh("git diff --cached --name-only"))
	}
	if msg := stagedText("Arthur", stage()); !strings.Contains(msg, "already staged") {
		t.Errorf("after staging: %q", msg)
	}
	sh("git commit -qm arthur")
	if msg := stagedText("Arthur", stage()); !strings.Contains(msg, "already committed") {
		t.Errorf("after committing: %q", msg)
	}
	if msg := stagedText("Zaphod", repo.StageOut{}); !strings.Contains(msg, "no edits") {
		t.Errorf("with no edits: %q", msg)
	}
}

func TestSharedTreeIsFresh(t *testing.T) {
	c := &checkout{}
	taken := time.Now()
	c.settle(c.bump(), "tree-after-the-command", taken)
	if got := c.treeSince(taken.Add(-time.Second)); got != "tree-after-the-command" {
		t.Fatalf("a snapshot taken after the tool ended was not shared: %q", got)
	}
	if got := c.treeSince(taken.Add(time.Second)); got != "" {
		t.Fatalf("a snapshot from before the tool ended was shared: %q", got)
	}
	c.settle(c.bump(), "checkpoint", time.Time{})
	if got := c.treeSince(taken.Add(-time.Second)); got != "" {
		t.Fatalf("a checkpoint was shared as a tree snapshot: %q", got)
	}
}

func TestReadOnlyToolSkipsChanges(t *testing.T) {
	a, _ := stubAgent(t)
	t.Cleanup(func() { a.hub.forgetChanges(a) })
	due := func() bool {
		a.hub.changes.mu.Lock()
		defer a.hub.changes.mu.Unlock()
		return a.hub.changes.timers[a] != nil
	}
	a.mu.Lock()
	a.ToolStart("t1", "Read", "guide.md", "Read")
	a.ToolEnd("t1", "42 lines", false)
	a.mu.Unlock()
	if due() {
		t.Fatal("a tool that only reads scheduled a new diff")
	}
	a.mu.Lock()
	a.ToolStart("t2", "mcp__vogon__poetry", "", "Think")
	a.ToolEnd("t2", "ok", false)
	a.mu.Unlock()
	if !due() {
		t.Fatal("a tool that can write did not schedule a new diff")
	}
}
