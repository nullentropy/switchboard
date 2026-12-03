package repo

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"

	"switchboard/host"
)

type Ops interface {
	Git(dir string, env []string, args ...string) (string, error)
	Root(dir string) string
	Top(dir string) (string, error)
	Branch(dir string) (string, error)
	UpstreamRef(dir string) string
	AddWorktree(dir, home, name string) (path, branch, top string, err error)
	Leftovers(w Worktree) (string, error)
	Conflicts(w Worktree) ([]string, error)
	RemoveWorktree(w Worktree) error
	Checkpoint(dir, ref string) (string, error)
	Restore(dir, sha string) error
	DropCheckpoints(dir, id string)
	Changes(dir string, checkpoints []string, max int) (Patch, error)
	Show(top, spec string) (string, error)
	Work(in WorkIn) WorkOut
	HashEdits(cwd string, paths []string) map[string]string
	Files(dir string) []string
	Policy(dir string) (root string, data []byte, err error)
	BundleFile(dir string, refs []string) (string, error)
	FetchBundleFile(dir, path string, refspecs []string) error
}

type Worktree struct {
	Cwd, Repo, Worktree, Branch string
}

type Direct struct {
	H host.Host
}

func For(h host.Host) Ops {
	if r, ok := h.(interface{ Repo() Ops }); ok {
		if ops := r.Repo(); ops != nil {
			return ops
		}
	}
	return Direct{H: h}
}

const remoteGitTimeout = 30 * time.Minute

func (d Direct) run(dir string, env []string, timeout time.Duration, args ...string) (host.Result, error) {
	if timeout == 0 && !d.H.IsLocal() {
		timeout = remoteGitTimeout
	}
	return d.H.Run(context.Background(), host.Cmd{Argv: append([]string{"git", "-C", dir}, args...), Env: env, Timeout: timeout})
}

func (d Direct) Git(dir string, env []string, args ...string) (string, error) {
	r, err := d.run(dir, env, 0, args...)
	if err != nil {
		return "", fmt.Errorf("git %s: %w", args[0], err)
	}
	if r.Code != 0 {
		msg := strings.TrimSpace(string(r.Err))
		if msg == "" {
			msg = fmt.Sprintf("exit status %d", r.Code)
		}
		return "", fmt.Errorf("git %s: %s", args[0], msg)
	}
	if r.Cut {
		return "", fmt.Errorf("git %s: its output is larger than Switchboard reads", args[0])
	}
	return strings.TrimSpace(string(r.Out)), nil
}

func (d Direct) raw(dir string, args ...string) (string, error) {
	r, err := d.run(dir, nil, 0, args...)
	if err != nil {
		return "", fmt.Errorf("git %s: %w", args[0], err)
	}
	if r.Code != 0 {
		return "", fmt.Errorf("git %s: exit status %d", args[0], r.Code)
	}
	if r.Cut {
		return "", fmt.Errorf("git %s: its output is larger than Switchboard reads", args[0])
	}
	return string(r.Out), nil
}

func (d Direct) Show(top, spec string) (string, error) {
	return d.raw(top, "show", spec)
}

func (d Direct) Root(dir string) string {
	common, err := d.Git(dir, nil, "rev-parse", "--path-format=absolute", "--git-common-dir")
	if err != nil {
		return ""
	}
	if filepath.Base(common) == ".git" {
		return filepath.Dir(common)
	}
	top, _ := d.Git(dir, nil, "rev-parse", "--show-toplevel")
	return top
}

func (d Direct) Top(dir string) (string, error) {
	return d.Git(dir, nil, "rev-parse", "--show-toplevel")
}

func (d Direct) Branch(dir string) (string, error) {
	r, err := d.run(dir, nil, 0, "branch", "--show-current")
	if err != nil {
		return "", err
	}
	if r.Code != 0 {
		return "", fmt.Errorf("git branch: exit status %d", r.Code)
	}
	return strings.TrimSpace(string(r.Out)), nil
}

var slugBad = regexp.MustCompile(`[^a-z0-9]+`)

func Slug(s string) string {
	s = strings.Trim(slugBad.ReplaceAllString(strings.ToLower(s), "-"), "-")
	if len(s) > 32 {
		s = strings.TrimRight(s[:32], "-")
	}
	if s == "" {
		s = "session"
	}
	return s
}

func (d Direct) AddWorktree(dir, home, name string) (path, branch, wtTop string, err error) {
	top, err := d.Git(dir, nil, "rev-parse", "--show-toplevel")
	if err != nil {
		return "", "", "", err
	}
	rel, _ := d.Git(dir, nil, "rev-parse", "--show-prefix")
	root := d.Root(dir)
	path = filepath.Join(home, filepath.Base(root)+"-"+name)
	branch = "switchboard/" + name
	if _, err := d.Git(top, nil, "worktree", "add", "--no-track", "-b", branch, path, d.fetchUpstream(top)); err != nil {
		return "", "", "", err
	}
	wtTop, _ = d.Git(path, nil, "rev-parse", "--show-toplevel")
	if sub := filepath.Join(path, rel); rel != "" {
		if _, err := d.H.Stat(context.Background(), sub); err == nil {
			return sub, branch, wtTop, nil
		}
	}
	return path, branch, wtTop, nil
}

const FetchTimeout = 3 * time.Second

func (d Direct) UpstreamRef(dir string) string {
	ref := d.upstreamName(dir)
	if ref == "" {
		return ""
	}
	if _, err := d.Git(dir, nil, "rev-parse", "--verify", "-q", ref+"^{commit}"); err != nil {
		return ""
	}
	return ref
}

func (d Direct) upstreamName(dir string) string {
	ref, err := d.Git(dir, nil, "symbolic-ref", "-q", "refs/remotes/origin/HEAD")
	if err != nil || !strings.HasPrefix(ref, "refs/remotes/origin/") {
		return ""
	}
	return ref
}

func (d Direct) fetchUpstream(top string) string {
	ref := d.upstreamName(top)
	if ref == "" {
		return "HEAD"
	}
	r, err := d.run(top, []string{"GIT_TERMINAL_PROMPT=0"}, FetchTimeout, "fetch", "--quiet", "--no-tags", "--no-recurse-submodules",
		"origin", "+refs/heads/"+strings.TrimPrefix(ref, "refs/remotes/origin/")+":"+ref)
	if err != nil || r.Code != 0 {
		return "HEAD"
	}
	return ref
}

func (d Direct) worktreeTop(w Worktree) string {
	if w.Worktree == "" {
		return ""
	}
	top, err := d.Git(w.Cwd, nil, "rev-parse", "--show-toplevel")
	if err != nil {
		return w.Worktree
	}
	return top
}

func WorktreeTop(o Ops, w Worktree) string {
	if w.Worktree == "" {
		return ""
	}
	top, err := o.Top(w.Cwd)
	if err != nil {
		return w.Worktree
	}
	return top
}

func (d Direct) reachable() error {
	if d.H.State() == host.Unreachable {
		return host.ErrOffline
	}
	return nil
}

func (d Direct) present(p string) (bool, error) {
	_, err := d.H.Stat(context.Background(), p)
	switch {
	case err == nil:
		return true, nil
	case errors.Is(err, fs.ErrNotExist):
		return false, nil
	}
	return false, err
}

func (d Direct) checkedTop(w Worktree) (string, error) {
	if w.Worktree == "" {
		return "", nil
	}
	ok, err := d.present(w.Worktree)
	if err != nil || !ok {
		return "", err
	}
	top, err := d.Git(w.Cwd, nil, "rev-parse", "--show-toplevel")
	if err != nil {
		if ok, serr := d.present(w.Cwd); serr == nil && !ok {
			return w.Worktree, nil
		}
		return "", err
	}
	return top, nil
}

func (d Direct) Leftovers(w Worktree) (string, error) {
	if err := d.reachable(); err != nil {
		return "", err
	}
	top, err := d.checkedTop(w)
	if err != nil || top == "" {
		return "", err
	}
	var parts []string
	st, err := d.Git(top, nil, "status", "--porcelain", "--ignored")
	if err != nil {
		return "", err
	}
	if st != "" {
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
			parts = append(parts, counted(changed, "uncommitted change"))
		}
		if len(ignored) > 0 {
			parts = append(parts, counted(len(ignored), "git-ignored file")+" ("+NameSome(ignored, 5)+")")
		}
	}
	base, err := d.Git(w.Repo, nil, "rev-parse", "HEAD")
	if err != nil {
		return "", err
	}
	ahead := []string{"HEAD", "^" + base}
	if up := d.UpstreamRef(top); up != "" {
		ahead = append(ahead, "^"+up)
	}
	n, err := d.Git(top, nil, append([]string{"rev-list", "--count"}, ahead...)...)
	if err != nil {
		return "", err
	}
	if c, _ := strconv.Atoi(n); c > 0 && !d.landedIn(top, base, ahead) {
		parts = append(parts, counted(c, "commit")+" not merged into "+filepath.Base(w.Repo))
	}
	return strings.Join(parts, " and "), nil
}

func counted(n int, noun string) string {
	if n == 1 {
		return "1 " + noun
	}
	return strconv.Itoa(n) + " " + noun + "s"
}

func (d Direct) landedIn(top, base string, ahead []string) bool {
	out, err := d.Git(top, nil, append([]string{"log", "--format=", "--name-only", "--no-renames"}, ahead...)...)
	if err != nil {
		return false
	}
	for _, p := range strings.Split(out, "\n") {
		if p != "" && d.blobAt(top, "HEAD", p) != d.blobAt(top, base, p) {
			return false
		}
	}
	return true
}

func (d Direct) Conflicts(w Worktree) ([]string, error) {
	if err := d.reachable(); err != nil {
		return nil, err
	}
	if w.Repo == "" {
		return nil, nil
	}
	top, err := d.checkedTop(w)
	if err != nil || top == "" {
		return nil, err
	}
	base, err := d.Git(w.Repo, nil, "rev-parse", "HEAD")
	if err != nil {
		return nil, err
	}
	r, err := d.run(top, nil, 0, "merge-tree", "--write-tree", "--name-only", "--no-messages", base, "HEAD")
	switch {
	case err != nil:
		return nil, fmt.Errorf("git merge-tree: %w", err)
	case r.Code == 0:
		return nil, nil
	case r.Code == 1:
		lines := strings.Split(strings.TrimSpace(string(r.Out)), "\n")
		return lines[1:], nil
	}
	return nil, fmt.Errorf("git merge-tree: exit status %d", r.Code)
}

func NameSome(names []string, n int) string {
	if len(names) <= n {
		return strings.Join(names, ", ")
	}
	return fmt.Sprintf("%s and %d more", strings.Join(names[:n], ", "), len(names)-n)
}

func (d Direct) RemoveWorktree(w Worktree) error {
	top := d.worktreeTop(w)
	if top == "" {
		return nil
	}
	if _, err := d.Git(w.Repo, nil, "worktree", "remove", "--force", top); err != nil {
		return err
	}
	if w.Branch != "" {
		_, _ = d.Git(w.Repo, nil, "branch", "-D", w.Branch)
	}
	return nil
}

func CheckpointRef(id string, n int) string {
	return fmt.Sprintf("refs/switchboard/checkpoints/%s/%d", id, n)
}

func (d Direct) snapshotTree(dir string) (string, error) {
	ctx := context.Background()
	tmp, err := d.H.TempFile(ctx, "switchboard-index-")
	if err != nil {
		return "", err
	}
	defer d.H.Remove(ctx, tmp)
	seeded := false
	idx, err := d.Git(dir, nil, "rev-parse", "--path-format=absolute", "--git-path", "index")
	if err == nil {
		seeded = d.H.CopyFile(ctx, idx, tmp) == nil
	}
	if !seeded {
		_ = d.H.Remove(ctx, tmp)
	}
	env := []string{"GIT_INDEX_FILE=" + tmp}
	if _, err := d.Git(dir, env, "add", "-A", "."); err != nil {
		return "", err
	}
	return d.Git(dir, env, "write-tree")
}

func (d Direct) Checkpoint(dir, ref string) (string, error) {
	top, err := d.Git(dir, nil, "rev-parse", "--show-toplevel")
	if err != nil {
		return "", err
	}
	tree, err := d.snapshotTree(top)
	if err != nil {
		return "", err
	}
	args := []string{"commit-tree", tree, "-m", "switchboard checkpoint"}
	if head, err := d.Git(top, nil, "rev-parse", "--verify", "-q", "HEAD"); err == nil && head != "" {
		args = append(args, "-p", head)
	}
	sha, err := d.Git(top, []string{"GIT_AUTHOR_NAME=switchboard", "GIT_AUTHOR_EMAIL=switchboard@localhost",
		"GIT_COMMITTER_NAME=switchboard", "GIT_COMMITTER_EMAIL=switchboard@localhost"}, args...)
	if err != nil {
		return "", err
	}
	if _, err := d.Git(top, nil, "update-ref", ref, sha); err != nil {
		return "", err
	}
	return sha, nil
}

func (d Direct) Restore(dir, sha string) error {
	ctx := context.Background()
	top, err := d.Git(dir, nil, "rev-parse", "--show-toplevel")
	if err != nil {
		return err
	}
	now, err := d.snapshotTree(top)
	if err != nil {
		return err
	}
	added, err := d.Git(top, nil, "diff", "--name-only", "--no-renames", "--diff-filter=A", sha+"^{tree}", now)
	if err != nil {
		return err
	}
	tmp, err := d.H.TempFile(ctx, "switchboard-index-")
	if err != nil {
		return err
	}
	_ = d.H.Remove(ctx, tmp)
	defer d.H.Remove(ctx, tmp)
	env := []string{"GIT_INDEX_FILE=" + tmp}
	if _, err := d.Git(top, env, "read-tree", sha+"^{tree}"); err != nil {
		return err
	}
	if _, err := d.Git(top, env, "checkout-index", "-a", "-f"); err != nil {
		return err
	}
	for _, p := range strings.Split(added, "\n") {
		if p != "" {
			_ = d.H.Remove(ctx, filepath.Join(top, p))
		}
	}
	return nil
}

func (d Direct) DropCheckpoints(dir, id string) {
	refs, err := d.Git(dir, nil, "for-each-ref", "--format=%(refname)", "refs/switchboard/checkpoints/"+id+"/")
	if err != nil {
		return
	}
	for _, r := range strings.Split(refs, "\n") {
		if r != "" {
			_, _ = d.Git(dir, nil, "update-ref", "-d", r)
		}
	}
}

func (d Direct) Files(dir string) []string {
	out, err := d.Git(dir, nil, "ls-files", "-co", "--exclude-standard")
	if err == nil {
		if out == "" {
			return nil
		}
		return strings.Split(out, "\n")
	}
	if !d.H.IsLocal() {
		return nil
	}
	var files []string
	_ = filepath.WalkDir(dir, func(p string, e os.DirEntry, err error) error {
		if err != nil || len(files) >= 5000 {
			return filepath.SkipDir
		}
		name := e.Name()
		if e.IsDir() && p != dir && (strings.HasPrefix(name, ".") || name == "node_modules") {
			return filepath.SkipDir
		}
		if !e.IsDir() {
			rel, _ := filepath.Rel(dir, p)
			files = append(files, rel)
		}
		return nil
	})
	return files
}

const PolicyFile = ".switchboard.json"

func (d Direct) Policy(dir string) (string, []byte, error) {
	root := d.Root(dir)
	if root == "" {
		return "", nil, nil
	}
	b, err := d.H.ReadFile(context.Background(), filepath.Join(root, PolicyFile), 1<<20)
	if errors.Is(err, host.ErrNotExist) {
		return root, nil, nil
	}
	return root, b, err
}

func (d Direct) BundleFile(dir string, refs []string) (string, error) {
	ctx := context.Background()
	tmp, err := d.H.TempFile(ctx, "switchboard-bundle-")
	if err != nil {
		return "", err
	}
	if _, err := d.Git(dir, nil, append([]string{"bundle", "create", tmp}, refs...)...); err != nil {
		_ = d.H.Remove(ctx, tmp)
		return "", err
	}
	return tmp, nil
}

func (d Direct) FetchBundleFile(dir, path string, refspecs []string) error {
	_, err := d.Git(dir, nil, append([]string{"fetch", "--no-tags", path}, refspecs...)...)
	return err
}

func (d Direct) realPath(p string) string {
	if !d.H.IsLocal() {
		return filepath.Clean(p)
	}
	return RealPath(p)
}

func RealPath(p string) string {
	rest := ""
	for dir := filepath.Clean(p); ; dir = filepath.Dir(dir) {
		if r, err := filepath.EvalSymlinks(dir); err == nil {
			return filepath.Join(r, rest)
		}
		if filepath.Dir(dir) == dir {
			return p
		}
		rest = filepath.Join(filepath.Base(dir), rest)
	}
}

func DiffPaths(top, cwd, p string, real func(string) string) []string {
	var out []string
	rel := func(abs string) {
		if r, err := filepath.Rel(real(top), real(abs)); err == nil && !strings.HasPrefix(r, "..") {
			out = append(out, filepath.ToSlash(r))
		}
	}
	if filepath.IsAbs(p) {
		rel(p)
		return out
	}
	rel(filepath.Join(cwd, p))
	return append(out, filepath.ToSlash(filepath.Clean(p)))
}

func (d Direct) repoPath(top, cwd, p string) string {
	if ps := DiffPaths(top, cwd, p, d.realPath); len(ps) > 0 {
		return ps[0]
	}
	return ""
}
