package repo

import (
	"context"
	"maps"
	"path/filepath"
	"slices"
	"strings"
)

type WorkIn struct {
	Cwd         string              `json:"cwd"`
	Repo        string              `json:"repo,omitempty"`
	Worktree    string              `json:"worktree,omitempty"`
	WorkBranch  string              `json:"workBranch,omitempty"`
	Ignored     []string            `json:"ignored,omitempty"`
	Checkpoints []string            `json:"checkpoints,omitempty"`
	Touched     map[string]string   `json:"touched,omitempty"`
	Edited      []string            `json:"edited,omitempty"`
	Others      []map[string]string `json:"others,omitempty"`
}

type FileWork struct {
	Path   string `json:"path"`
	Status string `json:"status"`
}

type WorkOut struct {
	Folder    string     `json:"folder,omitempty"`
	Files     []FileWork `json:"files"`
	Merged    bool       `json:"merged"`
	Left      string     `json:"left,omitempty"`
	Conflicts []string   `json:"conflicts,omitempty"`
	Err       string     `json:"err,omitempty"`
}

func (d Direct) workBlob(top, path string) string {
	if st, err := d.H.Stat(context.Background(), filepath.Join(top, path)); err != nil || st.Dir {
		return ""
	}
	sha, _ := d.Git(top, nil, "hash-object", "--", path)
	return sha
}

func (d Direct) blobAt(top, rev, path string) string {
	sha, _ := d.Git(top, nil, "rev-parse", "-q", "--verify", rev+":"+path)
	return sha
}

func (d Direct) committedSince(top, base, path, blob string) bool {
	if base == "" {
		return false
	}
	out, err := d.Git(top, nil, "log", "--format=%H", base+"..HEAD", "--", path)
	if err != nil || out == "" {
		return false
	}
	for _, c := range strings.Split(out, "\n") {
		if d.blobAt(top, c, path) == blob {
			return true
		}
	}
	return false
}

func (d Direct) HashEdits(cwd string, paths []string) map[string]string {
	top, err := d.Git(cwd, nil, "rev-parse", "--show-toplevel")
	if err != nil {
		return nil
	}
	blobs := map[string]string{}
	for _, p := range paths {
		if r := d.repoPath(top, cwd, p); r != "" {
			blobs[r] = d.workBlob(top, r)
		}
	}
	return blobs
}

func (d Direct) shellEdits(top, base string, others []map[string]string) []string {
	tree, err := d.snapshotTree(top)
	if err != nil {
		return nil
	}
	out, err := d.Git(top, nil, "diff", "--name-only", "--no-renames", base, tree)
	if err != nil || out == "" {
		return nil
	}
	var paths []string
	for _, p := range strings.Split(out, "\n") {
		if !slices.ContainsFunc(others, func(t map[string]string) bool { _, ok := t[p]; return ok }) {
			paths = append(paths, p)
		}
	}
	return paths
}

func (d Direct) Work(in WorkIn) WorkOut {
	w := WorkOut{Files: []FileWork{}}
	if err := d.reachable(); err != nil {
		w.Err = "could not check: " + err.Error()
		return w
	}
	top, err := d.Git(in.Cwd, nil, "rev-parse", "--show-toplevel")
	if err != nil {
		w.Err = "not in a git repository"
		return w
	}
	w.Folder = top
	paths := map[string]bool{}
	for p := range in.Touched {
		paths[p] = true
	}
	for _, p := range in.Edited {
		if r := d.repoPath(top, in.Cwd, p); r != "" {
			paths[r] = true
		}
	}
	base, from := FirstCheckpoint(in.Checkpoints), d.changeBase(top, in.Checkpoints)
	if in.Worktree == "" && from != "" {
		for _, p := range d.shellEdits(top, from, in.Others) {
			paths[p] = true
		}
	}
	landed := in.Repo
	if landed == "" {
		landed = top
	}
	merged := true
	for _, p := range slices.Sorted(maps.Keys(paths)) {
		now := d.workBlob(top, p)
		mine, ok := in.Touched[p]
		if !ok {
			mine = now
		}
		if from != "" && mine == d.blobAt(top, from, p) {
			continue
		}
		status := "changed_since"
		switch {
		case mine == d.blobAt(top, "HEAD", p) || mine == d.blobAt(landed, "HEAD", p) || d.committedSince(top, base, p, mine):
			status = "committed"
		case mine == now:
			status = "uncommitted"
		}
		merged = merged && status == "committed"
		w.Files = append(w.Files, FileWork{Path: p, Status: status})
	}
	if in.Worktree != "" {
		wt := Worktree{Cwd: in.Cwd, Repo: in.Repo, Worktree: in.Worktree, Branch: in.WorkBranch, Ignored: in.Ignored}
		left, err := d.Leftovers(wt)
		if err != nil {
			left = "changes Switchboard could not check"
		}
		w.Left = left
		merged = merged && left == ""
		w.Conflicts, _ = d.Conflicts(wt)
	}
	w.Merged = merged
	return w
}
