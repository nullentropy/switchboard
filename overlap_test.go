package main

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	caution "github.com/nullentropy/caution"
)

func nodeTips(n caution.Node) []string {
	var out []string
	if s, ok := n.Prop("tip").(string); ok && s != "" {
		out = append(out, s)
	}
	for _, c := range kidsOf(n) {
		out = append(out, nodeTips(c)...)
	}
	return out
}

func hasTip(n *caution.PanelNode, parts ...string) bool {
	return slices.ContainsFunc(nodeTips(n), func(tip string) bool {
		for _, p := range parts {
			if !strings.Contains(tip, p) {
				return false
			}
		}
		return true
	})
}

func TestOverlapBadgesBothSessions(t *testing.T) {
	h := testHub(t, map[string]string{}, "")
	repo := t.TempDir()
	ford := wallSession(t, h, Meta{Title: "Ford", Cwd: repo, Repo: repo, Touched: map[string]string{"guide/earth.md": "a", "towel.txt": "b"}})
	arthur := wallSession(t, h, Meta{Title: "Arthur", Cwd: filepath.Join(t.TempDir(), "wt"), Repo: repo, Worktree: filepath.Join(t.TempDir(), "wt"), Touched: map[string]string{"guide/earth.md": "c"}})
	elsewhere := wallSession(t, h, Meta{Title: "Marvin", Cwd: t.TempDir(), Repo: t.TempDir(), Touched: map[string]string{"guide/earth.md": "d"}})
	ended := wallSession(t, h, Meta{Title: "Agrajag", Cwd: repo, Repo: repo, Touched: map[string]string{"towel.txt": "e"}})
	finished := wallSession(t, h, Meta{Title: "Slartibartfast", Cwd: repo, Repo: repo, Touched: map[string]string{"guide/earth.md": "f"}})
	for _, a := range []*Agent{ford, arthur, elsewhere} {
		a.State = Working
	}
	ended.State = Ended
	finished.State = Done

	if got := h.overlaps(ford); len(got) != 1 || got[0] != (overlap{Path: "guide/earth.md", With: "Arthur"}) {
		t.Fatalf("Ford's overlaps %+v", got)
	}
	if got := h.overlaps(elsewhere); len(got) != 0 {
		t.Fatalf("a session in another repo overlaps %+v", got)
	}
}

func TestBusyRepoCheckoutOnAsk(t *testing.T) {
	h, m, _ := guardHub(t)
	t.Setenv("HOME", t.TempDir())
	repo := testRepo(t)
	h.settings.LastCwd = repo
	wallSession(t, h, Meta{Title: "Ford", Cwd: repo, Repo: repoRoot("", repo)})

	if _, err := m.call("start_session", map[string]any{"folder": repo, "prompt": "Write the Guide entry", "title": "Arthur", "worktree": false}); err != nil {
		t.Fatal(err)
	}
	if s := h.Agents()[1].Snapshot(); s.Meta.WorkBranch != "" || s.Meta.Cwd != repo {
		t.Fatalf("worktree false in a busy repo runs in %s on branch %s", s.Meta.Cwd, s.Meta.WorkBranch)
	}
	if _, err := m.call("start_session", map[string]any{"folder": repo, "prompt": "Find a towel", "title": "Zaphod"}); err != nil {
		t.Fatal(err)
	}
	if s := h.Agents()[2].Snapshot(); s.Meta.WorkBranch == "" {
		t.Fatalf("with worktree left out, a session in a busy repo runs in %s with no worktree", s.Meta.Cwd)
	}
}

func TestMergeTreeFindsConflict(t *testing.T) {
	repo := testRepo(t)
	cwd, branch, err := addWorktree("", repo, t.TempDir(), "improbability")
	if err != nil {
		t.Fatal(err)
	}
	m := Meta{Title: "Zaphod", Cwd: cwd, Repo: repoRoot("", repo), Worktree: cwd, WorkBranch: branch}
	if got, err := mergeConflicts(m); err != nil || len(got) != 0 {
		t.Fatalf("a fresh worktree conflicts: %v %v", got, err)
	}
	os.WriteFile(filepath.Join(cwd, "magrathea", "a.txt"), []byte("infinite"), 0o644)
	commitAll(t, cwd, "magrathea/a.txt")
	os.WriteFile(filepath.Join(repo, "magrathea", "a.txt"), []byte("finite"), 0o644)
	commitAll(t, repo, "magrathea/a.txt")

	got, err := mergeConflicts(m)
	if err != nil || !slices.Equal(got, []string{"magrathea/a.txt"}) {
		t.Fatalf("conflicts %v %v", got, err)
	}
	if w := workOf(Snapshot{Meta: m}, nil); !slices.Equal(w.Conflicts, []string{"magrathea/a.txt"}) {
		t.Fatalf("session_changes conflicts %v", w.Conflicts)
	}

	r := newOpenRig(t, 1, 0)
	a := r.others[0]
	a.hub = r.v.hub
	a.mu.Lock()
	a.Meta.Cwd, a.Meta.Repo, a.Meta.Worktree, a.Meta.WorkBranch = m.Cwd, m.Repo, m.Worktree, m.WorkBranch
	a.mu.Unlock()
	a.refreshBranch()
	if s := a.Snapshot(); !slices.Equal(s.Conflicts, []string{"magrathea/a.txt"}) {
		t.Fatalf("the session's snapshot has conflicts %v", s.Conflicts)
	}
	r.v.agentChanged(a)
	r.w.Settle()
	var shown bool
	r.do(func() { shown = hasTip(r.v.tiles[a].node, "Conflicts with ", "in 1 file\nmagrathea/a.txt") })
	if !shown {
		t.Fatal("the tile does not show the conflict")
	}
}

func TestOverlapsFollowEdits(t *testing.T) {
	h := testHub(t, map[string]string{}, "")
	repo := testRepo(t)
	ford := wallSession(t, h, Meta{Title: "Ford", Cwd: repo, Repo: repo, Touched: map[string]string{"magrathea/a.txt": "a"}})
	arthur := wallSession(t, h, Meta{Title: "Arthur", Cwd: repo, Repo: repo})
	ford.State, arthur.State = Working, Working
	if got := h.overlaps(ford); len(got) != 0 {
		t.Fatalf("before Arthur edits anything Ford overlaps %+v", got)
	}
	arthur.noteEdits([]string{"magrathea/a.txt"})
	if got := h.overlaps(ford); len(got) != 1 || got[0] != (overlap{Path: "magrathea/a.txt", With: "Arthur"}) {
		t.Fatalf("after Arthur edits the same file Ford overlaps %+v", got)
	}
	arthur.mu.Lock()
	arthur.Meta.Title = "Trillian"
	arthur.mu.Unlock()
	if got := h.overlaps(ford); len(got) != 1 || got[0].With != "Trillian" {
		t.Fatalf("after the rename Ford overlaps %+v", got)
	}
	arthur.mu.Lock()
	arthur.State = Ended
	arthur.mu.Unlock()
	if got := h.overlaps(ford); len(got) != 0 {
		t.Fatalf("after Arthur ended Ford overlaps %+v", got)
	}
}

func TestChangedCountFollowsClaims(t *testing.T) {
	h := testHub(t, map[string]string{}, "")
	ford := wallSession(t, h, Meta{Title: "Ford", Cwd: "/galaxy", Repo: "/galaxy", Touched: map[string]string{"guide.md": "a"}})
	if n := ford.changedFileCount(); n != 1 {
		t.Fatalf("one touched file counts as %d", n)
	}
	ford.claimShell(towelClaim())
	if n := ford.changedFileCount(); n != 2 {
		t.Fatalf("after a shell command changed a second file the count is %d", n)
	}
}

func TestConflictTipTrimsSharedDir(t *testing.T) {
	files := []string{"backend/magrathea/app/actions.go", "backend/magrathea/apptest/m.go"}
	for i := range 8 {
		files = append(files, fmt.Sprintf("backend/magrathea/app/f%d.go", i))
	}
	got := strings.Split(conflictTip("main", files), "\n")
	want := []string{"Conflicts with main in 10 files", "app/actions.go", "apptest/m.go", "app/f0.go", "app/f1.go", "app/f2.go", "app/f3.go", "app/f4.go", "and 3 more"}
	if !slices.Equal(got, want) {
		t.Fatalf("tip %q", got)
	}
}
