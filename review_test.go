package main

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"switchboard/driver"
	"switchboard/repo"
)

func TestNoteSurvivesEditAbove(t *testing.T) {
	h, zaphod, dir := driveSession(t, "Zaphod")
	mustAnnotate(t, zaphod, noteArgs("path", drivePath, "start", 10.0, "note", minutesWhy))
	snap := computeChanges("", dir, zaphod.Snapshot().Meta.Checkpoints, repo.ChangeLimits, repo.Known{})
	writeDrive(t, dir, strings.Replace(driveAfter, "import \"time\"\n", "import \"time\"\n\nvar Towel = 42\n", 1))

	c := h.settleNotes(zaphod, zaphod.Snapshot().Meta.Notes, snap)
	if len(c.notes) != 1 || c.notes[0].at != 10 {
		t.Fatalf("placed against the snapshot: %+v", c.notes)
	}
	onlyNote(t, zaphod)
}

func TestBraceOnlyEditShowsNoNote(t *testing.T) {
	_, _, dir, c := annotatedDrive(t, noteArgs("path", drivePath, "start", 9.0, "end", 11.0, "note", minutesWhy))
	brace := []repo.FileDiff{repo.EditFile(filepath.Join(dir, drivePath), []repo.DiffLine{{Kind: ' ', New: 30, Text: "func Towel() {"}, {Kind: '+', New: 31, Text: "}"}})}
	if _, spots, _ := inlineSpots(brace, c.notes); len(spots) != 0 {
		t.Fatalf("a note showed on an edit that only adds }: %+v", spots)
	}
	blank := []repo.FileDiff{repo.EditFile(filepath.Join(dir, drivePath), []repo.DiffLine{{Kind: ' ', New: 9, Text: "func Jump(cfg Config) time.Duration {"}, {Kind: '+', New: 10, Text: ""}})}
	if _, spots, _ := inlineSpots(blank, c.notes); len(spots) != 0 {
		t.Fatalf("a note showed on an edit that shares only its context line: %+v", spots)
	}
}

func TestHugeDiffHidesNotes(t *testing.T) {
	h, zaphod, _ := driveSession(t, "Zaphod")
	mustAnnotate(t, zaphod, noteArgs("path", drivePath, "start", 10.0, "note", minutesWhy))
	c := computeChanges("", zaphod.Snapshot().Meta.Cwd, zaphod.Snapshot().Meta.Checkpoints, repo.ChangeLimits, repo.Known{})
	for i := range c.files {
		c.files[i].TooLarge, c.files[i].Lines = true, nil
	}
	if got := h.settleNotes(zaphod, zaphod.Snapshot().Meta.Notes, c); len(got.notes) != 0 {
		t.Fatalf("a too-large diff shows notes: %+v", got.notes)
	}
	onlyNote(t, zaphod)
	c = computeChanges("", zaphod.Snapshot().Meta.Cwd, zaphod.Snapshot().Meta.Checkpoints, repo.DiffLimits{FileLines: 2, TotalLines: 2, LineBytes: 2000}, repo.Known{})
	h.settleNotes(zaphod, zaphod.Snapshot().Meta.Notes, c)
	onlyNote(t, zaphod)
}

func TestNoteRangeTrimmedAndCapped(t *testing.T) {
	_, zaphod, dir := driveSession(t, "Zaphod")
	out := mustAnnotate(t, zaphod, noteArgs("path", drivePath, "start", 1.0, "end", 11.0, "note", minutesWhy))
	n := onlyNote(t, zaphod)
	if n.Start != 8 || len(n.Lines) != 4 || !slices.Equal(n.Changed, []int{2}) || !strings.Contains(out, ":8-11") {
		t.Fatalf("stored %d lines from %d, changed %v, reply %q", len(n.Lines), n.Start, n.Changed, out)
	}
	var big strings.Builder
	big.WriteString(driveAfter)
	for i := range 60 {
		big.WriteString("var Towel" + strings.Repeat("x", i) + " = 42\n")
	}
	writeDrive(t, dir, big.String())
	if _, err := zaphod.Annotate(noteArgs("path", drivePath, "start", 12.0, "end", 72.0, "note", minutesWhy)); err == nil || !strings.Contains(err.Error(), "lines") {
		t.Fatalf("a 61-line note: %v", err)
	}
}

func TestDismissedNoteStaysDismissed(t *testing.T) {
	h, zaphod, _ := driveSession(t, "Zaphod")
	mustAnnotate(t, zaphod, noteArgs("path", drivePath, "start", 10.0, "note", minutesWhy))
	id := onlyNote(t, zaphod).ID
	zaphod.DismissNote(id)
	if _, err := zaphod.Annotate(noteArgs("path", drivePath, "start", 9.0, "end", 10.0, "note", "Really, minutes.")); err == nil || !strings.Contains(err.Error(), "dismissed") {
		t.Fatalf("rewrite of a dismissed range: %v", err)
	}
	if _, err := zaphod.Annotate(noteArgs("action", "replace", "id", id, "note", "Really, minutes.")); err == nil || !strings.Contains(err.Error(), "dismissed") {
		t.Fatalf("replace of a dismissed note: %v", err)
	}
	mustAnnotate(t, zaphod, noteArgs("path", drivePath, "side", "old", "start", 10.0, "note", "Seconds were 60 times too short."))
	again := testHub(t, map[string]string{}, h.path)
	if a := again.agentByID(zaphod.Meta.ID); a == nil || len(a.Meta.Dismissed) != 1 {
		t.Fatal("the dismissal was not saved")
	}
}

func TestWholeFile(t *testing.T) {
	file := []string{"a", "b", "c", "x", "d", "e", "f", "g"}
	diff := []repo.DiffLine{
		{Kind: '@', Text: "@@ -3,2 +3,3 @@"}, {Kind: ' ', Old: 3, New: 3, Text: "c"}, {Kind: '+', New: 4, Text: "x"}, {Kind: ' ', Old: 4, New: 5, Text: "d"},
		{Kind: '@', Text: "@@ -6,1 +6,0 @@"}, {Kind: '-', Old: 6, Text: "Z"},
	}
	want := []repo.DiffLine{
		{Kind: ' ', Old: 1, New: 1, Text: "a"}, {Kind: ' ', Old: 2, New: 2, Text: "b"}, {Kind: ' ', Old: 3, New: 3, Text: "c"}, {Kind: '+', New: 4, Text: "x"},
		{Kind: ' ', Old: 4, New: 5, Text: "d"}, {Kind: ' ', Old: 5, New: 6, Text: "e"}, {Kind: '-', Old: 6, Text: "Z"},
		{Kind: ' ', Old: 7, New: 7, Text: "f"}, {Kind: ' ', Old: 8, New: 8, Text: "g"},
	}
	if got := wholeFile(diff, file); !slices.Equal(got, want) {
		t.Fatalf("whole file:\n%+v\nwant\n%+v", got, want)
	}
}

func TestHunksGoToTheirSession(t *testing.T) {
	hunk := func(at int, text string) []repo.DiffLine {
		return []repo.DiffLine{{Kind: '@', Text: "@@"}, {Kind: ' ', Old: at, New: at, Text: "}"}, {Kind: '+', New: at + 1, Text: text}}
	}
	f := repo.FileDiff{Path: "towel.go", Lines: slices.Concat(hunk(1, "var Mine = 1"), hunk(9, "var Theirs = 2"), hunk(20, "var Nobody = 3"))}
	gs := []reviewGroup{{have: true, c: changes{top: "/heart", files: []repo.FileDiff{f}}}, {have: true, c: changes{top: "/heart", files: []repo.FileDiff{f}}}}
	claims := []map[string]*repo.Lines{
		{"towel.go": {Added: map[string]bool{"var Mine = 1": true}}},
		{"towel.go": {Added: map[string]bool{"var Theirs = 2": true}}},
	}
	attribute(gs, func(i int) map[string]*repo.Lines { return claims[i] })
	for i, want := range [][]string{{"var Mine = 1", "var Nobody = 3"}, {"var Theirs = 2", "var Nobody = 3"}} {
		var got []string
		for _, l := range gs[i].c.files[0].Lines {
			if l.Kind == '+' {
				got = append(got, l.Text)
			}
		}
		if !slices.Equal(got, want) || gs[i].c.added != len(want) {
			t.Fatalf("session %d shows %v (+%d), want %v", i, got, gs[i].c.added, want)
		}
	}
}

func TestBranchAgainstBase(t *testing.T) {
	dir := testRepo(t)
	cwd, branch, err := addWorktree("", dir, t.TempDir(), "deep-thought")
	if err != nil {
		t.Fatal(err)
	}
	os.WriteFile(filepath.Join(cwd, "answer.txt"), []byte("42\n"), 0o644)
	commitAll(t, cwd, "answer.txt")
	os.WriteFile(filepath.Join(cwd, "towel.txt"), []byte("bring one\n"), 0o644)
	os.WriteFile(filepath.Join(dir, "vogon.txt"), []byte("poetry\n"), 0o644)
	commitAll(t, dir, "vogon.txt")
	h := testHub(t, map[string]string{}, filepath.Join(t.TempDir(), "state.json"))
	a := wallSession(t, h, Meta{Title: "Deep Thought", Cwd: cwd, Repo: repoRoot("", dir), Worktree: cwd, WorkBranch: branch, Base: "main"})
	g := h.sessionGroup(a)
	var got []string
	for _, f := range g.c.files {
		got = append(got, f.Path)
	}
	if !slices.Equal(got, []string{"answer.txt", "towel.txt"}) || g.base != "main" {
		t.Fatalf("branch against %q shows %v (%s)", g.base, got, g.c.err)
	}
}

func TestSideBySideRows(t *testing.T) {
	d := newDiffView()
	d.split = true
	d.src = []repo.DiffLine{{Kind: ' '}, {Kind: '-'}, {Kind: '-'}, {Kind: '+'}, {Kind: ' '}, {Kind: '+'}}
	if got := d.pairs(); !slices.Equal(got, [][2]int{{0, 0}, {1, 3}, {2, -1}, {4, 4}, {-1, 5}}) {
		t.Fatalf("rows %v", got)
	}
}

func TestReviewAgentCannotWrite(t *testing.T) {
	h, zaphod, _ := driveSession(t, "Zaphod")
	h.bins = map[string]string{"codex": "/usr/bin/false", "claude": "/usr/bin/false", "gemini": "/usr/bin/false"}
	a, err := h.reviewAgentFor(ReviewRef{Session: zaphod.Meta.ID})
	if err != nil {
		t.Fatal(err)
	}
	a.SetMode("acceptEdits")
	a.mu.Lock()
	a.ask(&Pending{Ask: driver.Ask{ReqID: "towel", Tool: "Bash", Input: map[string]any{"command": "echo 42 > towel.txt"}}})
	a.ask(&Pending{Ask: driver.Ask{ReqID: "question", Tool: "AskUserQuestion", Questions: []driver.Question{{Question: "Tea?"}}}})
	pending, cfg := slices.Clone(a.Pending), a.Config()
	a.mu.Unlock()
	if len(pending) != 1 || pending[0].ReqID != "question" || !cfg.ReadOnly || cfg.Mode != "plan" {
		t.Fatalf("the review's agent can write: pending %+v, config %+v", pending, cfg)
	}
	if got := sessionToolsFor(a.meta()); len(got) != 1 || got[0]["name"] != draftTool {
		t.Fatalf("the review's agent has tools %v", got)
	}
}

func TestAgentDraftsOnTheSession(t *testing.T) {
	h, zaphod, dir := driveSession(t, "Zaphod")
	ref := ReviewRef{Session: zaphod.Meta.ID}
	c := computeChanges("", dir, zaphod.Meta.Checkpoints, repo.ChangeLimits, repo.Known{})
	h.reviews.of = map[string]*reviewState{ref.key(): {have: true, d: reviewData{groups: []reviewGroup{{a: zaphod, title: "Zaphod", c: c, have: true}}}}}
	agent := wallSession(t, h, Meta{Title: "Review", Cwd: dir, Review: &ref})
	if _, err := agent.DraftComment(noteArgs("path", drivePath, "start", 10.0, "comment", "Minutes, not seconds.")); err != nil {
		t.Fatal(err)
	}
	cs := zaphod.meta().Comments
	if len(cs) != 1 || cs[0].By != "agent" || cs[0].Start != 10 || len(cs[0].Lines) != 1 || len(agent.meta().Comments) != 0 {
		t.Fatalf("drafted %+v", cs)
	}
	if !strings.Contains(commentsMessage(cs), drivePath+", line 10:") {
		t.Fatalf("message %q", commentsMessage(cs))
	}
}

func TestOnlyDiffLinesPostInline(t *testing.T) {
	fd := repo.FileDiff{Path: "towel.go", Lines: []repo.DiffLine{{Kind: '@'}, {Kind: ' ', Old: 9, New: 9}, {Kind: '+', New: 10}, {Kind: '+', New: 11}}}
	g := reviewGroup{c: changes{files: []repo.FileDiff{fd}}}
	in, out := splitPost([]Comment{
		{Path: "towel.go", Side: "new", Start: 10, End: 11, Text: "Two lines."},
		{Path: "towel.go", Side: "new", Start: 40, Text: "Outside the diff."},
	}, g)
	if len(in) != 1 || in[0]["line"] != 11 || in[0]["start_line"] != 10 || in[0]["side"] != "RIGHT" || len(out) != 1 || !strings.Contains(out[0], "Outside the diff.") {
		t.Fatalf("inline %v, summary %v", in, out)
	}
}

func TestPullRequestArgs(t *testing.T) {
	for _, c := range []struct {
		repo, pr string
		want     prTarget
	}{
		{"", "https://github.com/hhgttg/heart-of-gold/pull/42", prTarget{slug: "hhgttg/heart-of-gold", number: 42}},
		{"hhgttg/heart-of-gold", "#42", prTarget{slug: "hhgttg/heart-of-gold", number: 42}},
		{"git@github.com:hhgttg/heart-of-gold.git", "42", prTarget{slug: "hhgttg/heart-of-gold", number: 42}},
		{"~/code/heart-of-gold", "42", prTarget{folder: expandHome("~/code/heart-of-gold"), number: 42}},
	} {
		if got, err := parsePRArgs(c.repo, c.pr); err != nil || got != c.want {
			t.Fatalf("%q %q: %+v %v", c.repo, c.pr, got, err)
		}
	}
	if _, err := parsePRArgs("", "42"); err == nil {
		t.Fatal("a number with no repository was accepted")
	}
}

func TestThreadsFromPages(t *testing.T) {
	pages := `[{"id":1,"path":"towel.go","line":10,"side":"RIGHT","body":"Why?","user":{"login":"ford"}},
		{"id":2,"path":"towel.go","line":null,"side":"LEFT","body":"Old","user":{"login":"arthur"}}]
		[{"id":3,"in_reply_to_id":1,"path":"towel.go","line":10,"side":"RIGHT","body":"Because.","user":{"login":"zaphod"}}]`
	live, stale, err := readThreads(strings.NewReader(pages))
	if err != nil {
		t.Fatal(err)
	}
	if len(live) != 1 || len(live[0].posts) != 2 || live[0].posts[1].who != "zaphod" || live[0].side != "new" || len(stale) != 1 || stale[0].side != "old" {
		t.Fatalf("live %+v, stale %+v", live, stale)
	}
}
