package main

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"switchboard/platform"
)

func git(dir string, env []string, args ...string) (string, error) {
	cmd := platform.Command("git", append([]string{"-C", dir}, args...)...)
	cmd.Env = append(os.Environ(), env...)
	var out, errb bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &errb
	if err := cmd.Run(); err != nil {
		msg := strings.TrimSpace(errb.String())
		if msg == "" {
			msg = err.Error()
		}
		return "", fmt.Errorf("git %s: %s", args[0], msg)
	}
	return strings.TrimSpace(out.String()), nil
}

func gitRaw(dir string, args ...string) (string, error) {
	out, err := platform.Command("git", append([]string{"-C", dir}, args...)...).Output()
	if err != nil {
		return "", fmt.Errorf("git %s: %w", args[0], err)
	}
	return string(out), nil
}

func repoRoot(dir string) string {
	common, err := git(dir, nil, "rev-parse", "--path-format=absolute", "--git-common-dir")
	if err != nil {
		return ""
	}
	if filepath.Base(common) == ".git" {
		return filepath.Dir(common)
	}
	top, _ := git(dir, nil, "rev-parse", "--show-toplevel")
	return top
}

var slugBad = regexp.MustCompile(`[^a-z0-9]+`)

func slug(s string) string {
	s = strings.Trim(slugBad.ReplaceAllString(strings.ToLower(s), "-"), "-")
	if len(s) > 32 {
		s = strings.TrimRight(s[:32], "-")
	}
	if s == "" {
		s = "session"
	}
	return s
}

func worktreeHome() string {
	base, err := platform.DataDir()
	if err != nil {
		base = os.TempDir()
	}
	return filepath.Join(base, "switchboard", "worktrees")
}

func addWorktree(dir, home, name string) (path, branch string, err error) {
	top, err := git(dir, nil, "rev-parse", "--show-toplevel")
	if err != nil {
		return "", "", err
	}
	rel, _ := git(dir, nil, "rev-parse", "--show-prefix")
	root := repoRoot(dir)
	path = filepath.Join(home, filepath.Base(root)+"-"+name)
	branch = "switchboard/" + name
	if _, err := git(top, nil, "worktree", "add", "--no-track", "-b", branch, path, fetchUpstream(top)); err != nil {
		return "", "", err
	}
	if sub := filepath.Join(path, rel); rel != "" {
		if _, err := os.Stat(sub); err == nil {
			return sub, branch, nil
		}
	}
	return path, branch, nil
}

const fetchTimeout = 3 * time.Second

func upstreamRef(dir string) string {
	ref, err := git(dir, nil, "symbolic-ref", "-q", "refs/remotes/origin/HEAD")
	if err != nil || !strings.HasPrefix(ref, "refs/remotes/origin/") {
		return ""
	}
	return ref
}

func fetchUpstream(top string) string {
	ref := upstreamRef(top)
	if ref == "" {
		return "HEAD"
	}
	ctx, cancel := context.WithTimeout(context.Background(), fetchTimeout)
	defer cancel()
	cmd := platform.CommandContext(ctx, "git", "-C", top, "fetch", "--quiet", "--no-tags", "--no-recurse-submodules",
		"origin", "+refs/heads/"+strings.TrimPrefix(ref, "refs/remotes/origin/")+":"+ref)
	cmd.Env = append(os.Environ(), "GIT_TERMINAL_PROMPT=0")
	if err := cmd.Run(); err != nil {
		return "HEAD"
	}
	return ref
}

func worktreeTop(m Meta) string {
	if m.Worktree == "" {
		return ""
	}
	top, err := git(m.Cwd, nil, "rev-parse", "--show-toplevel")
	if err != nil {
		return m.Worktree
	}
	return top
}

func worktreeLeftovers(m Meta) (string, error) {
	top := worktreeTop(m)
	if top == "" {
		return "", nil
	}
	if _, err := os.Stat(top); err != nil {
		return "", nil
	}
	var parts []string
	if st, err := git(top, nil, "status", "--porcelain", "--ignored"); err == nil && st != "" {
		var changed int
		var ignored []string
		for _, line := range strings.Split(st, "\n") {
			if name, ok := strings.CutPrefix(line, "!! "); ok {
				ignored = append(ignored, name)
			} else {
				changed++
			}
		}
		if changed > 0 {
			parts = append(parts, fmt.Sprintf("%d uncommitted changes", changed))
		}
		if len(ignored) > 0 {
			parts = append(parts, fmt.Sprintf("%d git-ignored files (%s)", len(ignored), nameSome(ignored, 5)))
		}
	}
	base, err := git(m.Repo, nil, "rev-parse", "HEAD")
	if err != nil {
		return "", err
	}
	ahead := []string{"HEAD", "^" + base}
	if up := upstreamRef(top); up != "" {
		ahead = append(ahead, "^"+up)
	}
	if n, err := git(top, nil, append([]string{"rev-list", "--count"}, ahead...)...); err == nil && n != "0" && !landedIn(top, base, ahead) {
		parts = append(parts, n+" commits not merged into "+filepath.Base(m.Repo))
	}
	return strings.Join(parts, " and "), nil
}

func landedIn(top, base string, ahead []string) bool {
	out, err := git(top, nil, append([]string{"log", "--format=", "--name-only", "--no-renames"}, ahead...)...)
	if err != nil {
		return false
	}
	for _, p := range strings.Split(out, "\n") {
		if p != "" && blobAt(top, "HEAD", p) != blobAt(top, base, p) {
			return false
		}
	}
	return true
}

func mergeConflicts(m Meta) ([]string, error) {
	top := worktreeTop(m)
	if top == "" || m.Repo == "" {
		return nil, nil
	}
	if _, err := os.Stat(top); err != nil {
		return nil, nil
	}
	base, err := git(m.Repo, nil, "rev-parse", "HEAD")
	if err != nil {
		return nil, err
	}
	out, err := platform.Command("git", "-C", top, "merge-tree", "--write-tree", "--name-only", "--no-messages", base, "HEAD").Output()
	var exit *exec.ExitError
	switch {
	case err == nil:
		return nil, nil
	case errors.As(err, &exit) && exit.ExitCode() == 1:
		lines := strings.Split(strings.TrimSpace(string(out)), "\n")
		return lines[1:], nil
	}
	return nil, fmt.Errorf("git merge-tree: %w", err)
}

func nameSome(names []string, n int) string {
	if len(names) <= n {
		return strings.Join(names, ", ")
	}
	return fmt.Sprintf("%s and %d more", strings.Join(names[:n], ", "), len(names)-n)
}

func removeWorktree(m Meta) error {
	top := worktreeTop(m)
	if top == "" {
		return nil
	}
	if _, err := git(m.Repo, nil, "worktree", "remove", "--force", top); err != nil {
		return err
	}
	if m.WorkBranch != "" {
		_, _ = git(m.Repo, nil, "branch", "-D", m.WorkBranch)
	}
	return nil
}

func checkpointRef(id string, n int) string {
	return fmt.Sprintf("refs/switchboard/checkpoints/%s/%d", id, n)
}

func snapshotTree(dir string) (string, error) {
	f, err := os.CreateTemp("", "switchboard-index-*")
	if err != nil {
		return "", err
	}
	defer os.Remove(f.Name())
	seeded := false
	idx, err := git(dir, nil, "rev-parse", "--path-format=absolute", "--git-path", "index")
	if err == nil {
		if src, err := os.Open(idx); err == nil {
			_, err = io.Copy(f, src)
			src.Close()
			seeded = err == nil
		}
	}
	f.Close()
	if st, err := os.Stat(idx); seeded && err == nil {
		// Git trusts a cached entry unless it is as new as the index file, so a fresh copy would hide same-size edits made in the second of the last index write.
		_ = os.Chtimes(f.Name(), st.ModTime(), st.ModTime())
	}
	if !seeded {
		os.Remove(f.Name())
	}
	env := []string{"GIT_INDEX_FILE=" + f.Name()}
	if _, err := git(dir, env, "add", "-A", "."); err != nil {
		return "", err
	}
	return git(dir, env, "write-tree")
}

func checkpoint(dir, ref string) (string, error) {
	top, err := git(dir, nil, "rev-parse", "--show-toplevel")
	if err != nil {
		return "", err
	}
	tree, err := snapshotTree(top)
	if err != nil {
		return "", err
	}
	args := []string{"commit-tree", tree, "-m", "switchboard checkpoint"}
	if head, err := git(top, nil, "rev-parse", "--verify", "-q", "HEAD"); err == nil && head != "" {
		args = append(args, "-p", head)
	}
	sha, err := git(top, []string{"GIT_AUTHOR_NAME=switchboard", "GIT_AUTHOR_EMAIL=switchboard@localhost",
		"GIT_COMMITTER_NAME=switchboard", "GIT_COMMITTER_EMAIL=switchboard@localhost"}, args...)
	if err != nil {
		return "", err
	}
	if _, err := git(top, nil, "update-ref", ref, sha); err != nil {
		return "", err
	}
	return sha, nil
}

func restoreCheckpoint(dir, sha string) error {
	top, err := git(dir, nil, "rev-parse", "--show-toplevel")
	if err != nil {
		return err
	}
	now, err := snapshotTree(top)
	if err != nil {
		return err
	}
	added, err := git(top, nil, "diff", "--name-only", "--no-renames", "--diff-filter=A", sha+"^{tree}", now)
	if err != nil {
		return err
	}
	f, err := os.CreateTemp("", "switchboard-index-*")
	if err != nil {
		return err
	}
	f.Close()
	os.Remove(f.Name())
	defer os.Remove(f.Name())
	env := []string{"GIT_INDEX_FILE=" + f.Name()}
	if _, err := git(top, env, "read-tree", sha+"^{tree}"); err != nil {
		return err
	}
	if _, err := git(top, env, "checkout-index", "-a", "-f"); err != nil {
		return err
	}
	for _, p := range strings.Split(added, "\n") {
		if p != "" {
			os.Remove(filepath.Join(top, p))
		}
	}
	return nil
}

func dropCheckpoints(dir, id string) {
	refs, err := git(dir, nil, "for-each-ref", "--format=%(refname)", "refs/switchboard/checkpoints/"+id+"/")
	if err != nil {
		return
	}
	for _, r := range strings.Split(refs, "\n") {
		if r != "" {
			_, _ = git(dir, nil, "update-ref", "-d", r)
		}
	}
}

func projectFiles(dir string) []string {
	out, err := git(dir, nil, "ls-files", "-co", "--exclude-standard")
	if err == nil {
		if out == "" {
			return nil
		}
		return strings.Split(out, "\n")
	}
	var files []string
	_ = filepath.WalkDir(dir, func(p string, d os.DirEntry, err error) error {
		if err != nil || len(files) >= 5000 {
			return filepath.SkipDir
		}
		name := d.Name()
		if d.IsDir() && p != dir && (strings.HasPrefix(name, ".") || name == "node_modules") {
			return filepath.SkipDir
		}
		if !d.IsDir() {
			rel, _ := filepath.Rel(dir, p)
			files = append(files, rel)
		}
		return nil
	})
	return files
}
