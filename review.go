package main

import (
	"fmt"
	"slices"
	"strconv"
	"strings"
	"sync"
	"unicode"

	"switchboard/driver"
	"switchboard/repo"
)

type ReviewRef struct {
	Goal    string       `json:"goal,omitempty"`
	Session string       `json:"session,omitempty"`
	PR      *PullRequest `json:"pr,omitempty"`
	Told    string       `json:"told,omitempty"`
}

type Comment struct {
	ID    string   `json:"id"`
	Path  string   `json:"path"`
	Side  string   `json:"side"`
	Start int      `json:"start"`
	End   int      `json:"end,omitempty"`
	Lines []string `json:"lines,omitempty"`
	Text  string   `json:"text"`
	By    string   `json:"by,omitempty"`
}

func (r ReviewRef) key() string {
	switch {
	case r.PR != nil:
		return fmt.Sprintf("pr:%s#%d", r.PR.Repo, r.PR.Number)
	case r.Goal != "":
		return "goal:" + r.Goal
	}
	return "session:" + r.Session
}

func (r ReviewRef) same(o ReviewRef) bool { return r.key() == o.key() }

func (m Meta) readOnly() bool { return m.Review != nil }

func reviewable(m Meta) bool { return !m.readOnly() }

func (h *Hub) agentByID(id string) *Agent {
	for _, a := range h.Agents() {
		if a.meta().ID == id {
			return a
		}
	}
	return nil
}

func (h *Hub) reviewFor(a *Agent) (ReviewRef, bool) {
	if a == nil || a == h.Dispatcher {
		return ReviewRef{}, false
	}
	m := a.meta()
	switch {
	case m.Review != nil:
		r := *m.Review
		r.Told = ""
		return r, true
	case m.Goal != "":
		return ReviewRef{Goal: m.Goal}, true
	}
	return ReviewRef{Session: m.ID}, true
}

func (h *Hub) reviewSessions(r ReviewRef) []*Agent {
	if r.PR != nil {
		return nil
	}
	var out []*Agent
	for _, a := range h.Agents() {
		m := a.meta()
		if a == h.Dispatcher || !reviewable(m) {
			continue
		}
		if r.Goal != "" && m.Goal == r.Goal || r.Goal == "" && m.ID == r.Session {
			out = append(out, a)
		}
	}
	return out
}

func (h *Hub) reviewAgent(r ReviewRef) *Agent {
	for _, a := range h.Agents() {
		if m := a.meta(); m.Review != nil && m.Review.same(r) {
			return a
		}
	}
	return nil
}

type reviewGroup struct {
	a         *Agent
	title     string
	c         changes
	have      bool
	worktree  bool
	pr        bool
	base, cli string
}

func (g reviewGroup) file(path string) (repo.FileDiff, bool) {
	for _, f := range g.c.files {
		if f.Path == path {
			return f, true
		}
	}
	return repo.FileDiff{}, false
}

type reviewData struct {
	groups []reviewGroup
	pr     *prDetail
	err    string
}

func (d reviewData) group(a *Agent) (reviewGroup, bool) {
	for _, g := range d.groups {
		if g.a == a {
			return g, true
		}
	}
	return reviewGroup{}, false
}

func branchBase(m Meta) (sha, name string, err error) {
	ops := metaOps(m)
	top := worktreeTop(m)
	ref := ""
	if b := m.Base; b != "" {
		for _, r := range []string{"refs/heads/" + b, "refs/remotes/" + b, "refs/remotes/origin/" + b} {
			if _, err := ops.Git(top, nil, "rev-parse", "--verify", "-q", r+"^{commit}"); err == nil {
				ref = r
				break
			}
		}
	}
	if ref == "" {
		ref = ops.UpstreamRef(m.Repo)
	}
	name = strings.TrimPrefix(strings.TrimPrefix(ref, "refs/heads/"), "refs/remotes/")
	if ref == "" {
		head, err := ops.Git(m.Repo, nil, "rev-parse", "HEAD")
		if err != nil {
			return "", "", err
		}
		ref, name = head, head[:min(len(head), 7)]
		if b, err := ops.Git(m.Repo, nil, "symbolic-ref", "-q", "--short", "HEAD"); err == nil && b != "" {
			name = b
		}
	}
	sha, err = ops.Git(top, nil, "merge-base", ref, "HEAD")
	return sha, name, err
}

func (h *Hub) sessionGroup(a *Agent) reviewGroup {
	m := a.meta()
	g := reviewGroup{a: a, title: m.Title, worktree: m.Worktree != "" && m.WorkBranch != ""}
	if !g.worktree {
		c, ok := h.changesOf(a)
		if !ok {
			h.ensureChanges(a)
			return g
		}
		g.c, g.have = c, true
		return g
	}
	from, base, err := branchBase(m)
	if err != nil {
		g.c, g.have = changes{on: m.Host, err: err.Error()}, true
		return g
	}
	g.base, g.cli = base, h.finishCLI(m)
	changeSlots <- struct{}{}
	c := computeChanges(m.Host, m.Cwd, []string{from}, repo.ChangeLimits, repo.Known{})
	<-changeSlots
	if c.err == "" && !c.noGit {
		c.notes, _ = placeNotes(m.Notes, c)
	}
	g.c, g.have = c, true
	return g
}

func (h *Hub) computeReview(r ReviewRef, fetch bool, held reviewData) reviewData {
	if r.PR != nil {
		return h.computePull(r, fetch, held)
	}
	var d reviewData
	for _, a := range h.reviewSessions(r) {
		d.groups = append(d.groups, h.sessionGroup(a))
	}
	attribute(d.groups, func(i int) map[string]*repo.Lines { return claimsIn(d.groups[i].a, d.groups[i].c.top) })
	return d
}

func claimsIn(a *Agent, top string) map[string]*repo.Lines {
	m := a.meta()
	out := map[string]*repo.Lines{}
	for p, l := range a.lineClaims().Files {
		var rels []string
		if m.Host == "" {
			rels = diffPaths(top, m.Cwd, p)
		} else if r, ok := relOn(m.Host, top, joinOn(m.Host, m.Cwd, p)); ok {
			rels = []string{r}
		}
		for _, r := range rels {
			have := out[r]
			if have == nil {
				have = &repo.Lines{Added: map[string]bool{}, Removed: map[string]bool{}}
				out[r] = have
			}
			for t := range l.Added {
				have.Added[t] = true
			}
			for t := range l.Removed {
				have.Removed[t] = true
			}
		}
	}
	return out
}

func attribute(gs []reviewGroup, claims func(int) map[string]*repo.Lines) {
	held := map[int]map[string]*repo.Lines{}
	of := func(i int) map[string]*repo.Lines {
		if held[i] == nil {
			held[i] = claims(i)
		}
		return held[i]
	}
	shared := func(a, b reviewGroup) bool {
		return a.have && b.have && !a.worktree && !b.worktree && a.c.top != "" && a.c.on == b.c.on && a.c.top == b.c.top
	}
	keep := make([][]repo.FileDiff, len(gs))
	for i := range gs {
		keep[i] = gs[i].c.files
		var mates []int
		for j := range gs {
			if j != i && shared(gs[i], gs[j]) {
				mates = append(mates, j)
			}
		}
		if len(mates) == 0 {
			continue
		}
		keep[i] = nil
		for _, f := range gs[i].c.files {
			var theirs []*repo.Lines
			for _, j := range mates {
				theirs = append(theirs, of(j)[f.Path])
			}
			if g, ok := ownHunks(f, of(i)[f.Path], theirs); ok {
				keep[i] = append(keep[i], g)
			}
		}
	}
	for i := range gs {
		gs[i].c.files = keep[i]
		gs[i].c.added, gs[i].c.deleted = diffTotals(keep[i])
	}
}

func ownHunks(f repo.FileDiff, mine *repo.Lines, theirs []*repo.Lines) (repo.FileDiff, bool) {
	if len(f.Lines) == 0 || f.More > 0 {
		return f, true
	}
	var out []repo.DiffLine
	added, deleted := 0, 0
	for _, h := range hunksOf(f.Lines) {
		hunk := f.Lines[h[0] : h[1]+1]
		if !claimedBy(mine, hunk) && slices.ContainsFunc(theirs, func(l *repo.Lines) bool { return claimedBy(l, hunk) }) {
			continue
		}
		out = append(out, hunk...)
		for _, l := range hunk {
			switch l.Kind {
			case '+':
				added++
			case '-':
				deleted++
			}
		}
	}
	if len(out) == 0 {
		return f, false
	}
	f.Lines, f.Added, f.Deleted = out, added, deleted
	return f, true
}

func hunksOf(lines []repo.DiffLine) [][2]int {
	var out [][2]int
	for i, l := range lines {
		if l.Kind == '@' || len(out) == 0 {
			out = append(out, [2]int{i, i})
			continue
		}
		out[len(out)-1][1] = i
	}
	return out
}

func meaningful(s string) bool {
	return strings.ContainsFunc(s, func(r rune) bool { return unicode.IsLetter(r) || unicode.IsDigit(r) })
}

func claimedBy(l *repo.Lines, hunk []repo.DiffLine) bool {
	if l == nil {
		return false
	}
	real := slices.ContainsFunc(hunk, func(d repo.DiffLine) bool { return (d.Kind == '+' || d.Kind == '-') && meaningful(d.Text) })
	for _, d := range hunk {
		if d.Kind != '+' && d.Kind != '-' || real && !meaningful(d.Text) {
			continue
		}
		t := repo.ClipBytes(d.Text, repo.LineBytes)
		if d.Kind == '+' && l.Added[t] || d.Kind == '-' && l.Removed[t] {
			return true
		}
	}
	return false
}

func hunkRange(head string) (oldStart, oldN, newStart, newN int) {
	f := strings.Fields(head)
	if len(f) < 3 || len(f[1]) < 2 || len(f[2]) < 2 {
		return 0, 0, 0, 0
	}
	num := func(s string) (int, int) {
		a, b, ok := strings.Cut(s[1:], ",")
		start, _ := strconv.Atoi(a)
		n := 1
		if ok {
			n, _ = strconv.Atoi(b)
		}
		return start, n
	}
	oldStart, oldN = num(f[1])
	newStart, newN = num(f[2])
	return oldStart, oldN, newStart, newN
}

func wholeFile(lines []repo.DiffLine, file []string) []repo.DiffLine {
	var out []repo.DiffLine
	next, shift := 1, 0
	fill := func(to int) {
		for n := next; n <= to && n <= len(file); n++ {
			out = append(out, repo.DiffLine{Kind: ' ', Old: n + shift, New: n, Text: repo.ClipBytes(file[n-1], repo.LineBytes)})
		}
		next = max(next, to+1)
	}
	for _, l := range lines {
		switch l.Kind {
		case '@':
			oldStart, oldN, newStart, newN := hunkRange(l.Text)
			if oldN == 0 {
				oldStart++
			}
			if newN == 0 {
				newStart++
			}
			shift = oldStart - newStart
			fill(newStart - 1)
			shift = oldStart + oldN - newStart - newN
		case '+', ' ':
			out = append(out, l)
			next = max(next, l.New+1)
		default:
			out = append(out, l)
		}
	}
	fill(len(file))
	return out
}

func canWhole(f repo.FileDiff) bool {
	return len(f.Lines) > 0 && f.More == 0 && !f.TooLarge && !f.Binary && f.Status != 'A' && f.Status != 'D'
}

func selectionComment(lines []repo.DiffLine) (Comment, bool) {
	side := "old"
	if slices.ContainsFunc(lines, func(l repo.DiffLine) bool { return l.Kind == '+' || l.Kind == ' ' }) {
		side = "new"
	}
	c := Comment{Side: side}
	for _, l := range lines {
		n, ok := onSide(l, side)
		if !ok || n <= 0 {
			continue
		}
		if c.Start == 0 {
			c.Start = n
		}
		c.End = n
		c.Lines = append(c.Lines, l.Text)
	}
	if c.End == c.Start {
		c.End = 0
	}
	return c, c.Start > 0
}

func (c Comment) last() int { return max(c.End, c.Start) }

func commentSpot(lines []repo.DiffLine, c Comment) (from, after int, ok bool) {
	var run []int
	for i, l := range lines {
		if _, on := onSide(l, c.Side); on {
			run = append(run, i)
		}
	}
	best, bestDist := -1, 0
	for i := 0; len(c.Lines) > 0 && i+len(c.Lines) <= len(run); i++ {
		match := true
		for k, s := range c.Lines {
			if squash(lines[run[i+k]].Text) != squash(s) {
				match = false
				break
			}
		}
		if !match {
			continue
		}
		n, _ := onSide(lines[run[i]], c.Side)
		if d := dist(n, c.Start); best < 0 || d < bestDist {
			best, bestDist = i, d
		}
	}
	if best >= 0 {
		return run[best], run[best+len(c.Lines)-1], true
	}
	for _, i := range run {
		if n, _ := onSide(lines[i], c.Side); n >= c.Start && n <= c.last() {
			if !ok {
				from = i
			}
			after, ok = i, true
		}
	}
	return from, after, ok
}

func commentWhere(c Comment) string {
	if isFileComment(c) {
		return "the whole file"
	}
	word := "line"
	if c.Side == "old" {
		word = "removed line"
	}
	if c.End > c.Start {
		return fmt.Sprintf("%ss %d-%d", word, c.Start, c.End)
	}
	return fmt.Sprintf("%s %d", word, c.Start)
}

func commentsMessage(cs []Comment) string {
	var b strings.Builder
	b.WriteString("Review comments on your change:\n")
	for _, c := range cs {
		fmt.Fprintf(&b, "\n%s, %s:\n", c.Path, commentWhere(c))
		if len(c.Lines) > 0 {
			b.WriteString("```\n" + strings.Join(c.Lines, "\n") + "\n```\n")
		}
		b.WriteString(strings.TrimSpace(c.Text) + "\n")
	}
	return b.String()
}

func (a *Agent) editComments(fn func([]Comment) []Comment) {
	a.mu.Lock()
	a.Meta.Comments = fn(slices.Clone(a.Meta.Comments))
	a.mu.Unlock()
	a.hub.save()
	a.hub.each(func(v *View) { v.s.Update(func() { v.commentsChanged(a) }) })
}

func (a *Agent) AddComment(c Comment) Comment {
	c.ID, c.Text = driver.NewID()[:8], strings.TrimSpace(c.Text)
	a.editComments(func(cs []Comment) []Comment { return append(cs, c) })
	return c
}

func (a *Agent) SetComment(id, text string) {
	a.editComments(func(cs []Comment) []Comment {
		for i := range cs {
			if cs[i].ID == id {
				cs[i].Text, cs[i].By = strings.TrimSpace(text), ""
			}
		}
		return cs
	})
}

func (a *Agent) DropComments(ids ...string) {
	a.editComments(func(cs []Comment) []Comment {
		return slices.DeleteFunc(cs, func(c Comment) bool { return slices.Contains(ids, c.ID) })
	})
}

func commentIDs(cs []Comment) []string {
	out := make([]string, len(cs))
	for i, c := range cs {
		out[i] = c.ID
	}
	return out
}

func (h *Hub) SendComments(r ReviewRef) (int, error) {
	n := 0
	for _, a := range h.reviewSessions(r) {
		cs := a.meta().Comments
		if len(cs) == 0 {
			continue
		}
		if h.isArchived(a) {
			return n, fmt.Errorf("%s is archived. Restore it to send it a message", a.meta().Title)
		}
		a.Send(commentsMessage(cs))
		a.DropComments(commentIDs(cs)...)
		n += len(cs)
	}
	return n, nil
}

func (h *Hub) reviewComments(r ReviewRef) int {
	if r.PR != nil {
		if a := h.reviewAgent(r); a != nil {
			return len(a.meta().Comments)
		}
		return 0
	}
	n := 0
	for _, a := range h.reviewSessions(r) {
		n += len(a.meta().Comments)
	}
	return n
}

type reviewState struct {
	d              reviewData
	have           bool
	running, again bool
	fetch          bool
}

type heldReviews struct {
	mu sync.Mutex
	of map[string]*reviewState
}

func (h *Hub) reviewOf(r ReviewRef) (reviewData, bool) {
	h.reviews.mu.Lock()
	defer h.reviews.mu.Unlock()
	st := h.reviews.of[r.key()]
	if st == nil || !st.have {
		return reviewData{}, false
	}
	return st.d, true
}

func (h *Hub) refreshReview(r ReviewRef, fetch bool) {
	if h == nil {
		return
	}
	r.Told = ""
	k := r.key()
	h.reviews.mu.Lock()
	if h.reviews.of == nil {
		h.reviews.of = map[string]*reviewState{}
	}
	st := h.reviews.of[k]
	if st == nil {
		st = &reviewState{}
		h.reviews.of[k] = st
	}
	st.fetch = st.fetch || fetch
	if st.running {
		st.again = true
		h.reviews.mu.Unlock()
		return
	}
	if !h.chores.enter() {
		h.reviews.mu.Unlock()
		return
	}
	st.running = true
	h.reviews.mu.Unlock()
	go func() {
		defer h.chores.leave()
		for {
			h.reviews.mu.Lock()
			held, fetch := st.d, st.fetch
			st.fetch = false
			h.reviews.mu.Unlock()
			d := h.computeReview(r, fetch, held)
			h.reviews.mu.Lock()
			st.d, st.have = d, true
			again := st.again
			st.again, st.running = false, again
			h.reviews.mu.Unlock()
			h.each(func(v *View) { v.s.Update(func() { v.reviewReady(r) }) })
			if !again {
				return
			}
		}
	}()
}

func (h *Hub) reviewTitle(r ReviewRef) string {
	switch {
	case r.PR != nil:
		return fmt.Sprintf("%s#%d", r.PR.Repo, r.PR.Number)
	case r.Goal != "":
		return r.Goal
	}
	if a := h.agentByID(r.Session); a != nil {
		return a.meta().Title
	}
	return "a session"
}
