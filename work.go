package main

import (
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
)

type fileWork struct {
	Path   string `json:"path"`
	Status string `json:"status"`
}

type sessionWork struct {
	Session   string     `json:"session"`
	ID        string     `json:"id"`
	Folder    string     `json:"folder,omitempty"`
	Branch    string     `json:"branch,omitempty"`
	Files     []fileWork `json:"files"`
	Merged    bool       `json:"merged"`
	Left      string     `json:"worktree_left,omitempty"`
	Conflicts []string   `json:"conflicts,omitempty"`
	Err       string     `json:"error,omitempty"`
}

var turnByReport = map[string]string{
	"user":                " after a message from the user",
	"dispatcher":          " after your message",
	"user and dispatcher": " after messages from you and the user",
	"switchboard":         " after a message from Switchboard",
	"background":          " after its background work reported back",
}

var turnByName = map[string]string{
	"user":                "the user",
	"dispatcher":          "you",
	"user and dispatcher": "you and the user",
	"switchboard":         "Switchboard",
	"background":          "its background work",
}

func repoPath(top, cwd, p string) string {
	if ps := diffPaths(top, cwd, p); len(ps) > 0 {
		return ps[0]
	}
	return ""
}

func workBlob(top, path string) string {
	if st, err := os.Stat(filepath.Join(top, path)); err != nil || st.IsDir() {
		return ""
	}
	sha, _ := git(top, nil, "hash-object", "--", path)
	return sha
}

func blobAt(top, rev, path string) string {
	sha, _ := git(top, nil, "rev-parse", "-q", "--verify", rev+":"+path)
	return sha
}

func committedSince(top, base, path, blob string) bool {
	if base == "" {
		return false
	}
	out, err := git(top, nil, "log", "--format=%H", base+"..HEAD", "--", path)
	if err != nil || out == "" {
		return false
	}
	for _, c := range strings.Split(out, "\n") {
		if blobAt(top, c, path) == blob {
			return true
		}
	}
	return false
}

func (a *Agent) noteEdits(paths []string) {
	a.mu.Lock()
	cwd := a.Meta.Cwd
	a.mu.Unlock()
	top, err := git(cwd, nil, "rev-parse", "--show-toplevel")
	if err != nil {
		return
	}
	blobs := map[string]string{}
	for _, p := range paths {
		if r := repoPath(top, cwd, p); r != "" {
			blobs[r] = workBlob(top, r)
		}
	}
	if len(blobs) == 0 {
		return
	}
	a.mu.Lock()
	touched := maps.Clone(a.Meta.Touched)
	if touched == nil {
		touched = map[string]string{}
	}
	maps.Copy(touched, blobs)
	a.Meta.Touched = touched
	a.mu.Unlock()
	a.hub.save()
	a.hub.touchedChanged(a)
}

func (h *Hub) work(a *Agent) sessionWork {
	s := a.Snapshot()
	var others []Meta
	for _, b := range h.Agents() {
		if m := b.Snapshot().Meta; b != a && m.Repo != "" && m.Repo == s.Meta.Repo {
			others = append(others, m)
		}
	}
	return workOf(s, others)
}

func shellEdits(top, base string, others []Meta) []string {
	tree, err := snapshotTree(top)
	if err != nil {
		return nil
	}
	out, err := git(top, nil, "diff", "--name-only", "--no-renames", base, tree)
	if err != nil || out == "" {
		return nil
	}
	var paths []string
	for _, p := range strings.Split(out, "\n") {
		if !slices.ContainsFunc(others, func(m Meta) bool { _, ok := m.Touched[p]; return ok }) {
			paths = append(paths, p)
		}
	}
	return paths
}

func workOf(s Snapshot, others []Meta) sessionWork {
	w := sessionWork{Session: s.Meta.Title, ID: s.Meta.ID, Branch: s.Branch, Files: []fileWork{}}
	top, err := git(s.Meta.Cwd, nil, "rev-parse", "--show-toplevel")
	if err != nil {
		w.Err = "not in a git repository"
		return w
	}
	w.Folder = top
	paths := map[string]bool{}
	for p := range s.Meta.Touched {
		paths[p] = true
	}
	for _, e := range s.Entries {
		for _, f := range e.Diff {
			if r := repoPath(top, s.Meta.Cwd, f.path); r != "" {
				paths[r] = true
			}
		}
	}
	base, from := firstCheckpoint(s.Meta.Checkpoints), changeBase(top, s.Meta.Checkpoints)
	if s.Meta.Worktree == "" && from != "" {
		for _, p := range shellEdits(top, from, others) {
			paths[p] = true
		}
	}
	landed := s.Meta.Repo
	if landed == "" {
		landed = top
	}
	merged := true
	for _, p := range slices.Sorted(maps.Keys(paths)) {
		now := workBlob(top, p)
		mine, ok := s.Meta.Touched[p]
		if !ok {
			mine = now
		}
		if from != "" && mine == blobAt(top, from, p) {
			continue
		}
		status := "changed_since"
		switch {
		case mine == blobAt(top, "HEAD", p) || mine == blobAt(landed, "HEAD", p) || committedSince(top, base, p, mine):
			status = "committed"
		case mine == now:
			status = "uncommitted"
		}
		merged = merged && status == "committed"
		w.Files = append(w.Files, fileWork{Path: p, Status: status})
	}
	if s.Meta.Worktree != "" {
		left, err := worktreeLeftovers(s.Meta)
		if err != nil {
			left = "changes Switchboard could not check"
		}
		w.Left = left
		merged = merged && left == ""
		w.Conflicts, _ = mergeConflicts(s.Meta)
	}
	w.Merged = merged
	return w
}
