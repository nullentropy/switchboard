package main

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"switchboard/driver"
	"switchboard/host"
	"switchboard/repo"
)

type PullRequest struct {
	Repo   string `json:"repo"`
	Number int    `json:"number"`
	URL    string `json:"url,omitempty"`
	Title  string `json:"title,omitempty"`
	Author string `json:"author,omitempty"`
	Base   string `json:"base,omitempty"`
	Head   string `json:"head,omitempty"`
	Remote string `json:"remote,omitempty"`
}

type prPost struct {
	who, text, verdict string
	at                 time.Time
}

type prThread struct {
	id          int64
	path, side  string
	line, start int
	posts       []prPost
}

type prDetail struct {
	state, body string
	head        string
	talk        []prPost
	threads     []prThread
	stale       []prThread
}

const prTimeout = 5 * time.Minute

var (
	prLink   = regexp.MustCompile(`github\.com[/:]([\w.-]+)/([\w.-]+)/pull/(\d+)`)
	repoLink = regexp.MustCompile(`github\.com[/:]([\w.-]+)/([\w.-]+)`)
	repoSlug = regexp.MustCompile(`^[\w.-]+/[\w.-]+$`)
)

func slugOf(owner, name string) string { return owner + "/" + strings.TrimSuffix(name, ".git") }

type prTarget struct {
	slug, folder string
	number       int
}

func parsePRArgs(repoArg, prArg string) (prTarget, error) {
	var t prTarget
	prArg, repoArg = strings.TrimSpace(prArg), strings.TrimSpace(repoArg)
	if m := prLink.FindStringSubmatch(prArg); m != nil {
		t.slug = slugOf(m[1], m[2])
		t.number, _ = strconv.Atoi(m[3])
	} else if n, err := strconv.Atoi(strings.TrimPrefix(prArg, "#")); err == nil && n > 0 {
		t.number = n
	} else {
		return t, fmt.Errorf("pr must be a pull request number or link, not %q", prArg)
	}
	switch {
	case repoArg == "":
	case repoLink.MatchString(repoArg):
		m := repoLink.FindStringSubmatch(repoArg)
		slug := slugOf(m[1], m[2])
		if t.slug != "" && !strings.EqualFold(t.slug, slug) {
			return t, fmt.Errorf("the link is to a pull request in %s, not %s", t.slug, slug)
		}
		t.slug = slug
	case repoSlug.MatchString(repoArg) && !strings.HasPrefix(repoArg, "."):
		if t.slug == "" {
			t.slug = repoArg
		}
	default:
		t.folder = expandHome(repoArg)
	}
	if t.slug == "" && t.folder == "" {
		return t, errors.New("repo is needed: a local folder, owner/name, or a link to the repository")
	}
	return t, nil
}

func prRun(on, dir, stdin string, argv ...string) (string, error) {
	ctx, cancel := context.WithTimeout(context.Background(), prTimeout)
	defer cancel()
	c := host.Cmd{Argv: argv, Dir: dir, Env: []string{"GIT_TERMINAL_PROMPT=0", "GH_PROMPT_DISABLED=1"}, Timeout: prTimeout}
	if stdin != "" {
		c.Stdin = []byte(stdin)
	}
	r, err := hosts.get(on).Run(ctx, c)
	if err != nil {
		return "", err
	}
	if r.Code != 0 {
		msg := cmp.Or(strings.TrimSpace(string(r.Err)), fmt.Sprintf("%s exited with status %d", argv[0], r.Code))
		var body struct {
			Errors []any `json:"errors"`
		}
		if json.Unmarshal(r.Out, &body) == nil && len(body.Errors) > 0 {
			b, _ := json.Marshal(body.Errors)
			msg += ": " + string(b)
		}
		return string(r.Out), errors.New(msg)
	}
	return string(r.Out), nil
}

func remoteFor(on, dir, slug string) string {
	out, err := opsOn(on).Git(dir, nil, "remote", "-v")
	if err != nil {
		return ""
	}
	for _, line := range strings.Split(out, "\n") {
		f := strings.Fields(line)
		if len(f) < 2 {
			continue
		}
		if m := repoLink.FindStringSubmatch(f[1]); m != nil && strings.EqualFold(slugOf(m[1], m[2]), slug) {
			return f[0]
		}
	}
	return ""
}

func cloneDir(slug string) string {
	return filepath.Join(filepath.Dir(worktreeHome("")), "clones", filepath.FromSlash(slug))
}

func (h *Hub) findClone(slug string) (dir, remote string) {
	seen := map[string]bool{}
	for _, f := range append(h.recentFolders(""), cloneDir(slug)) {
		if _, err := os.Stat(f); err != nil {
			continue
		}
		root := repoRoot("", f)
		if root == "" || seen[root] {
			continue
		}
		seen[root] = true
		if r := remoteFor("", root, slug); r != "" {
			return root, r
		}
	}
	return "", ""
}

const prFields = "number,title,body,author,baseRefName,headRefName,headRefOid,url,state,comments,reviews"

type ghPull struct {
	Number   int
	Title    string
	Body     string
	URL      string
	State    string
	Author   struct{ Login string }
	BaseRef  string `json:"baseRefName"`
	HeadRef  string `json:"headRefName"`
	HeadOid  string `json:"headRefOid"`
	Comments []struct {
		Author    struct{ Login string }
		Body      string
		CreatedAt time.Time
	}
	Reviews []struct {
		Author      struct{ Login string }
		Body        string
		State       string
		SubmittedAt time.Time
	}
}

var verdicts = map[string]string{"APPROVED": "approved", "CHANGES_REQUESTED": "requested changes", "DISMISSED": "review dismissed"}

func viewPull(on, dir, slug string, n int) (ghPull, *prDetail, error) {
	argv := []string{"gh", "pr", "view", strconv.Itoa(n), "--json", prFields}
	if slug != "" {
		argv = append(argv, "--repo", slug)
	}
	out, err := prRun(on, dir, "", argv...)
	if err != nil {
		return ghPull{}, nil, err
	}
	var p ghPull
	if err := json.Unmarshal([]byte(out), &p); err != nil {
		return ghPull{}, nil, fmt.Errorf("read gh pr view: %w", err)
	}
	d := &prDetail{state: strings.ToLower(p.State), body: p.Body, head: p.HeadOid}
	for _, c := range p.Comments {
		d.talk = append(d.talk, prPost{who: c.Author.Login, text: c.Body, at: c.CreatedAt})
	}
	for _, r := range p.Reviews {
		if v := verdicts[r.State]; v != "" || strings.TrimSpace(r.Body) != "" {
			d.talk = append(d.talk, prPost{who: r.Author.Login, text: r.Body, verdict: v, at: r.SubmittedAt})
		}
	}
	slices.SortStableFunc(d.talk, func(a, b prPost) int { return a.at.Compare(b.at) })
	return p, d, nil
}

type ghReviewComment struct {
	ID        int64     `json:"id"`
	ReplyTo   int64     `json:"in_reply_to_id"`
	Path      string    `json:"path"`
	Line      *int      `json:"line"`
	StartLine *int      `json:"start_line"`
	Side      string    `json:"side"`
	Body      string    `json:"body"`
	Created   time.Time `json:"created_at"`
	User      struct {
		Login string `json:"login"`
	} `json:"user"`
}

func readThreads(r io.Reader) (live, stale []prThread, err error) {
	var all []ghReviewComment
	dec := json.NewDecoder(r)
	for {
		var page []ghReviewComment
		if err := dec.Decode(&page); err == io.EOF {
			break
		} else if err != nil {
			return nil, nil, err
		}
		all = append(all, page...)
	}
	var order []int64
	byID := map[int64]*prThread{}
	for _, c := range all {
		post := prPost{who: c.User.Login, text: c.Body, at: c.Created}
		if t := byID[c.ReplyTo]; c.ReplyTo != 0 && t != nil {
			t.posts = append(t.posts, post)
			byID[c.ID] = t
			continue
		}
		t := &prThread{id: c.ID, path: c.Path, side: "new", posts: []prPost{post}}
		if c.Side == "LEFT" {
			t.side = "old"
		}
		if c.Line != nil {
			t.line = *c.Line
		}
		if c.StartLine != nil {
			t.start = *c.StartLine
		}
		byID[c.ID] = t
		order = append(order, c.ID)
	}
	for _, id := range order {
		t := byID[id]
		if t.line == 0 {
			stale = append(stale, *t)
		} else {
			live = append(live, *t)
		}
	}
	return live, stale, nil
}

func readPull(on, dir string, pr PullRequest) (PullRequest, *prDetail, error) {
	p, d, err := viewPull(on, dir, pr.Repo, pr.Number)
	if err != nil {
		return pr, nil, err
	}
	pr.Title, pr.URL, pr.Author, pr.Base, pr.Head = p.Title, p.URL, p.Author.Login, p.BaseRef, p.HeadRef
	out, err := prRun(on, dir, "", "gh", "api", "--paginate", fmt.Sprintf("repos/%s/pulls/%d/comments", pr.Repo, pr.Number))
	if err != nil {
		return pr, d, err
	}
	d.threads, d.stale, err = readThreads(strings.NewReader(out))
	return pr, d, err
}

func pullRef(pr PullRequest) string {
	return fmt.Sprintf("refs/remotes/%s/pull/%d", pr.Remote, pr.Number)
}

func fetchPull(on, dir string, pr PullRequest, head string) error {
	fetch := func(from string) error {
		_, err := prRun(on, dir, "", "git", "-C", dir, "fetch", "--quiet", "--no-tags", "--no-recurse-submodules", pr.Remote,
			"+"+from+":"+pullRef(pr), fmt.Sprintf("+refs/heads/%s:refs/remotes/%s/%s", pr.Base, pr.Remote, pr.Base))
		return err
	}
	err := fetch(fmt.Sprintf("refs/pull/%d/head", pr.Number))
	if err != nil && head != "" {
		err = fetch(head)
	}
	return err
}

func (h *Hub) OpenPull(repoArg, prArg string) (*Agent, error) {
	t, err := parsePRArgs(repoArg, prArg)
	if err != nil {
		return nil, err
	}
	if p, err := whichOn("", nil, "gh"); err != nil || p == "" {
		return nil, errors.New("reviewing a pull request needs the GitHub CLI, gh, and it is not installed")
	}
	root, remote := "", ""
	if t.folder != "" {
		if root = repoRoot("", t.folder); root == "" {
			return nil, fmt.Errorf("%s is not in a git repository", t.folder)
		}
	}
	p, _, err := viewPull("", cmp.Or(root, os.TempDir()), t.slug, t.number)
	if err != nil {
		return nil, err
	}
	m := prLink.FindStringSubmatch(p.URL)
	if m == nil {
		return nil, fmt.Errorf("gh gave %q, which is not a GitHub pull request link", p.URL)
	}
	slug := slugOf(m[1], m[2])
	pr := PullRequest{Repo: slug, Number: p.Number, URL: p.URL, Title: p.Title, Author: p.Author.Login, Base: p.BaseRef, Head: p.HeadRef}
	ref := ReviewRef{PR: &pr}
	if a := h.reviewAgent(ref); a != nil {
		h.refreshReview(ref, true)
		return a, nil
	}
	switch {
	case root != "":
		if remote = remoteFor("", root, slug); remote == "" {
			return nil, fmt.Errorf("no remote of %s points to %s", root, slug)
		}
	default:
		if root, remote = h.findClone(slug); root == "" {
			dir := cloneDir(slug)
			if err := os.MkdirAll(filepath.Dir(dir), 0o755); err != nil {
				return nil, err
			}
			if _, err := prRun("", filepath.Dir(dir), "", "gh", "repo", "clone", slug, dir); err != nil {
				return nil, fmt.Errorf("clone %s: %w", slug, err)
			}
			root, remote = dir, remoteFor("", dir, slug)
			if remote == "" {
				return nil, fmt.Errorf("the clone of %s at %s has no remote for it", slug, dir)
			}
		}
	}
	pr.Remote = remote
	if err := fetchPull("", root, pr, p.HeadOid); err != nil {
		return nil, fmt.Errorf("fetch the pull request: %w", err)
	}
	home := worktreeHome("")
	if err := os.MkdirAll(home, 0o755); err != nil {
		return nil, err
	}
	name := fmt.Sprintf("review-%d-%s", pr.Number, driver.NewID()[:4])
	path, branch := filepath.Join(home, filepath.Base(root)+"-"+name), "switchboard/"+name
	if _, err := opsOn("").Git(root, nil, "worktree", "add", "--no-track", "-b", branch, path, pullRef(pr)); err != nil {
		return nil, err
	}
	ref = ReviewRef{PR: &pr}
	a, err := h.New(Meta{Title: clip(fmt.Sprintf("Review · %s#%d", repoName(slug), pr.Number), 40), Cwd: path, Mode: "plan",
		Review: &ref, Worktree: path, WorkBranch: branch, Base: remote + "/" + pr.Base}, false)
	if err != nil {
		_ = removeWorktree(Meta{Cwd: path, Repo: root, Worktree: path, WorkBranch: branch})
		return nil, err
	}
	h.refreshReview(ref, true)
	return a, nil
}

func repoName(slug string) string {
	_, name, _ := strings.Cut(slug, "/")
	return name
}

func (h *Hub) syncPull(a *Agent) (PullRequest, *prDetail, error) {
	m := a.meta()
	pr := *m.Review.PR
	next, d, err := readPull(m.Host, m.Repo, pr)
	if err != nil {
		return pr, d, err
	}
	if err := fetchPull(m.Host, m.Repo, next, d.head); err != nil {
		return pr, d, err
	}
	ops := metaOps(m)
	head, _ := ops.Git(m.Cwd, nil, "rev-parse", "HEAD")
	tip, _ := ops.Git(m.Cwd, nil, "rev-parse", pullRef(next))
	if tip != "" && tip != head {
		if dirty, err := ops.Git(m.Cwd, nil, "status", "--porcelain"); err == nil && dirty == "" {
			_, _ = ops.Git(m.Cwd, nil, "checkout", "--quiet", "-B", m.WorkBranch, pullRef(next))
		}
	}
	if next != pr {
		a.mu.Lock()
		r := *a.Meta.Review
		r.PR = &next
		a.Meta.Review = &r
		a.mu.Unlock()
		h.save()
	}
	return next, d, nil
}

func (h *Hub) computePull(r ReviewRef, fetch bool, held reviewData) reviewData {
	a := h.reviewAgent(r)
	if a == nil {
		return reviewData{err: "This review's session was removed. Ask the dispatcher to open the pull request again."}
	}
	d := reviewData{pr: held.pr}
	pr := *a.meta().Review.PR
	if fetch || d.pr == nil {
		next, detail, err := h.syncPull(a)
		pr = next
		if detail != nil {
			d.pr = detail
		}
		if err != nil {
			d.err = err.Error()
		}
	}
	m := a.meta()
	g := reviewGroup{a: a, title: pr.Title, worktree: true, pr: true}
	from, err := metaOps(m).Git(m.Cwd, nil, "merge-base", fmt.Sprintf("refs/remotes/%s/%s", pr.Remote, pr.Base), "HEAD")
	if err != nil {
		g.c, g.have = changes{on: m.Host, err: err.Error()}, true
	} else {
		changeSlots <- struct{}{}
		g.c = computeChanges(m.Host, m.Cwd, []string{from}, repo.ChangeLimits, repo.Known{})
		<-changeSlots
		g.have = true
	}
	d.groups = []reviewGroup{g}
	return d
}

func postSide(side string) string {
	if side == "old" {
		return "LEFT"
	}
	return "RIGHT"
}

func postable(c Comment, fd repo.FileDiff) bool {
	for _, h := range hunksOf(fd.Lines) {
		lo, hi := 0, 0
		for _, l := range fd.Lines[h[0] : h[1]+1] {
			if n, ok := onSide(l, c.Side); ok && n > 0 {
				if lo == 0 {
					lo = n
				}
				hi = n
			}
		}
		if lo > 0 && c.Start >= lo && c.last() <= hi {
			return true
		}
	}
	return false
}

func quoted(lines []string) string {
	var b strings.Builder
	for _, l := range lines {
		b.WriteString("> " + l + "\n")
	}
	return b.String()
}

func splitPost(cs []Comment, g reviewGroup) (inline []map[string]any, extra []string) {
	for _, c := range cs {
		fd, ok := g.file(c.Path)
		if !ok || !postable(c, fd) {
			extra = append(extra, fmt.Sprintf("**%s**, %s:\n%s\n%s", c.Path, commentWhere(c), quoted(c.Lines), c.Text))
			continue
		}
		m := map[string]any{"path": c.Path, "line": c.last(), "side": postSide(c.Side), "body": c.Text}
		if c.End > c.Start {
			m["start_line"], m["start_side"] = c.Start, postSide(c.Side)
		}
		inline = append(inline, m)
	}
	return inline, extra
}

var reviewEvents = []string{"COMMENT", "APPROVE", "REQUEST_CHANGES"}

func (h *Hub) PostReview(r ReviewRef, event, body string) (string, error) {
	if !slices.Contains(reviewEvents, event) {
		return "", fmt.Errorf("unknown review event %q", event)
	}
	a := h.reviewAgent(r)
	if a == nil {
		return "", errors.New("this review's session was removed")
	}
	m := a.meta()
	pr := *m.Review.PR
	d, ok := h.reviewOf(r)
	if !ok || len(d.groups) == 0 {
		return "", errors.New("the pull request's changes are still loading")
	}
	sha, err := metaOps(m).Git(m.Cwd, nil, "rev-parse", "HEAD")
	if err != nil {
		return "", err
	}
	inline, extra := splitPost(m.Comments, d.groups[0])
	text := strings.TrimSpace(strings.Join(append([]string{strings.TrimSpace(body)}, extra...), "\n\n"))
	if event == "COMMENT" && text == "" && len(inline) == 0 {
		return "", errors.New("write a comment or a summary to post")
	}
	payload := map[string]any{"commit_id": sha, "event": event}
	if text != "" {
		payload["body"] = text
	}
	if len(inline) > 0 {
		payload["comments"] = inline
	}
	js, _ := json.Marshal(payload)
	out, err := prRun(m.Host, m.Repo, string(js), "gh", "api", "--method", "POST", fmt.Sprintf("repos/%s/pulls/%d/reviews", pr.Repo, pr.Number), "--input", "-")
	if err != nil {
		return "", err
	}
	var resp struct {
		URL string `json:"html_url"`
	}
	_ = json.Unmarshal([]byte(out), &resp)
	a.DropComments(commentIDs(m.Comments)...)
	h.refreshReview(r, true)
	return cmp.Or(resp.URL, pr.URL), nil
}

func (m *mcpServer) openReview(_ context.Context, args toolArgs) (string, error) {
	pr := args.str("pr")
	if n, ok := args["pr"].(float64); ok {
		pr = strconv.Itoa(int(n))
	}
	a, err := m.hub.OpenPull(args.str("repo"), pr)
	if err != nil {
		return "", err
	}
	meta := a.meta()
	ref := *meta.Review
	p := ref.PR
	m.hub.each(func(v *View) {
		v.s.Update(func() {
			v.openReview(ref, nil)
			if v.review != nil {
				v.review.pane.focus()
			}
		})
	})
	return fmt.Sprintf("Opened %s#%d, %q by %s, in the review view. Its head is checked out at %s. The review's agent is session %q (id %s). Comments stay drafts until the user posts a review.",
		p.Repo, p.Number, p.Title, p.Author, meta.Cwd, meta.Title, meta.ID[:8]), nil
}
