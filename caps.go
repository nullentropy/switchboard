package main

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"switchboard/host"
)

const (
	defaultSessionCap = 6
	policyFile        = ".switchboard.json"
)

var sessionCapChoices = []int{2, 3, 4, 6, 8, 10, 12}

var goalCapChoices = []float64{5, 10, 20, 50, 100}

func (s Settings) sessionCap() int {
	switch {
	case s.NoSessionCap:
		return 0
	case s.SessionCap > 0:
		return s.SessionCap
	}
	return defaultSessionCap
}

type policy struct {
	AllowedModes []string `json:"allowedModes,omitempty"`
	MaxSessions  int      `json:"maxSessions,omitempty"`
	GoalCapUSD   float64  `json:"goalCapUSD,omitempty"`
	Worktree     struct {
		Use   string   `json:"use,omitempty"`
		Copy  []string `json:"copy,omitempty"`
		Setup string   `json:"setup,omitempty"`
	} `json:"worktree,omitzero"`
}

func (h *Hub) readPolicy(on, root string) (policy, error) {
	if root == "" {
		return policy{}, nil
	}
	return h.policies.fresh(on, root)
}

const (
	policyRemoteAge = 30 * time.Second
	policyFailedAge = 5 * time.Second
	policyShownAge  = 5 * time.Second
	policyDeadline  = 5 * time.Second
	policySettled   = 2 * time.Second
)

type policyKey struct{ on, root string }

type policyRead struct {
	raw     []byte
	p       policy
	err     error
	at      time.Time
	readAt  time.Time
	mod     time.Time
	size    int64
	loading bool
}

func (r *policyRead) same(o policyRead) bool {
	return bytes.Equal(r.raw, o.raw) && fmt.Sprint(r.err) == fmt.Sprint(o.err)
}

type policies struct {
	mu sync.Mutex
	m  map[policyKey]*policyRead
}

func (c *policies) entry(k policyKey) *policyRead {
	e := c.m[k]
	if e == nil {
		e = &policyRead{}
		if c.m == nil {
			c.m = map[policyKey]*policyRead{}
		}
		c.m[k] = e
	}
	return e
}

func parsePolicy(file string, raw []byte, err error) (policy, error) {
	var p policy
	if err != nil {
		return p, fmt.Errorf("read %s: %w", file, err)
	}
	if raw == nil {
		return p, nil
	}
	if err := json.Unmarshal(raw, &p); err != nil {
		return policy{}, fmt.Errorf("%s is not valid JSON (%v); fix it before starting a session there", file, err)
	}
	return p, nil
}

func (c *policies) load(on, root string) (policyRead, bool) {
	k := policyKey{on, root}
	file := filepath.Join(root, policyFile)
	var next policyRead
	if on == "" {
		st, err := os.Stat(file)
		c.mu.Lock()
		e := c.entry(k)
		if err == nil && e.mod.Equal(st.ModTime()) && e.size == st.Size() && e.readAt.Sub(e.mod) > policySettled {
			e.at, e.loading = time.Now(), false
			same := *e
			c.mu.Unlock()
			return same, false
		}
		c.mu.Unlock()
		var raw []byte
		if err == nil {
			raw, err = os.ReadFile(file)
			next.mod, next.size = st.ModTime(), st.Size()
		}
		if errors.Is(err, fs.ErrNotExist) {
			raw, err = nil, nil
		}
		next.raw = raw
		next.p, next.err = parsePolicy(file, raw, err)
	} else {
		ctx, cancel := context.WithTimeout(context.Background(), policyDeadline)
		raw, err := hosts.get(on).ReadFile(ctx, path.Join(root, policyFile), 1<<20)
		cancel()
		if errors.Is(err, fs.ErrNotExist) {
			raw, err = nil, nil
		}
		next.raw = raw
		next.p, next.err = parsePolicy(file, raw, err)
	}
	next.at = time.Now()
	next.readAt = next.at
	c.mu.Lock()
	e := c.entry(k)
	changed := !e.same(next)
	*e = next
	c.mu.Unlock()
	return next, changed
}

func (c *policies) fresh(on, root string) (policy, error) {
	if on != "" {
		c.mu.Lock()
		e := c.entry(policyKey{on, root})
		age, p, err := time.Since(e.at), e.p, e.err
		known := !e.at.IsZero()
		c.mu.Unlock()
		if known && err == nil && age < policyRemoteAge {
			return p, err
		}
	}
	r, _ := c.load(on, root)
	return r.p, r.err
}

func (c *policies) shown(on, root string, changed func()) (policy, error) {
	if root == "" {
		return policy{}, nil
	}
	age := policyShownAge
	if on != "" {
		age = policyRemoteAge
	}
	c.mu.Lock()
	e := c.entry(policyKey{on, root})
	p, err := e.p, e.err
	if err != nil && on != "" {
		age = policyFailedAge
	}
	start := !e.loading && (e.at.IsZero() || time.Since(e.at) >= age)
	if start {
		e.loading = true
	}
	c.mu.Unlock()
	if start {
		go func() {
			if _, moved := c.load(on, root); moved {
				changed()
			}
		}()
	}
	return p, err
}

func tighter[T int | float64](a, b T) T {
	switch {
	case a <= 0:
		return b
	case b <= 0:
		return a
	}
	return min(a, b)
}

func (h *Hub) checkPolicyMode(on, dir, mode string) error {
	return h.checkPolicyModeAt(on, repoRoot(on, dir), mode)
}

func (h *Hub) checkPolicyModeAt(on, root, mode string) error {
	if on != "" && hostState(on) != host.Connected {
		return fmt.Errorf("%s is unreachable, so the repo's %s cannot be checked; change the mode when it is back", on, policyFile)
	}
	p, err := h.readPolicy(on, root)
	if err != nil {
		return err
	}
	mode = cmp.Or(mode, "default")
	if len(p.AllowedModes) > 0 && !slices.Contains(p.AllowedModes, mode) {
		return fmt.Errorf("%s in %s allows only %s, not %s", policyFile, root, strings.Join(p.AllowedModes, ", "), mode)
	}
	return nil
}

func (h *Hub) allowedModes(on, dir, root string) []string {
	if on != "" && hostState(on) != host.Connected {
		return nil
	}
	if root == "" {
		root = repoRoot(on, dir)
	}
	p, err := h.readPolicy(on, root)
	if err != nil {
		return nil
	}
	return p.AllowedModes
}

func (h *Hub) policyMode(on, dir, mode string) string {
	p, err := h.readPolicy(on, repoRoot(on, dir))
	mode = cmp.Or(mode, "default")
	if err != nil || len(p.AllowedModes) == 0 || slices.Contains(p.AllowedModes, mode) {
		return mode
	}
	best := ""
	for _, m := range p.AllowedModes {
		r, ok := modeRank[m]
		if !ok || r > modeRank[mode] {
			continue
		}
		if best == "" || r > modeRank[best] {
			best = m
		}
	}
	if best == "" {
		best = slices.MinFunc(p.AllowedModes, func(a, b string) int { return modeRank[a] - modeRank[b] })
	}
	return best
}

func (h *Hub) repoCap(on, root string) (int, error) {
	p, err := h.readPolicy(on, root)
	return p.MaxSessions, err
}

func (a *Agent) holdsSlot() bool {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.claimed || a.State == Starting || a.State == Working || a.State == NeedsYou
}

func (h *Hub) slotFor(on, root string) string {
	all, here := 0, 0
	for _, a := range h.Agents() {
		if !a.holdsSlot() {
			continue
		}
		a.mu.Lock()
		if a.Meta.Host == on {
			all++
			if root != "" && a.Meta.Repo == root {
				here++
			}
		}
		a.mu.Unlock()
	}
	if c := h.Settings().hostCap(on); c > 0 && all >= c {
		if on != "" {
			return fmt.Sprintf("%d of %d sessions are running on %s, the cap set in Settings", all, c, on)
		}
		return fmt.Sprintf("%d of %d sessions are running, the cap in Settings", all, c)
	}
	c, err := h.repoCap(on, root)
	if err != nil {
		return fmt.Sprintf("the cap in %s's %s cannot be read now (%v)", filepath.Base(root), policyFile, err)
	}
	if c > 0 && here >= c {
		return fmt.Sprintf("%d of %d sessions in %s are running, the cap in its %s", here, c, filepath.Base(root), policyFile)
	}
	return ""
}

func (h *Hub) holdForSlot(a *Agent, from string) {
	a.mu.Lock()
	a.Meta.Held = true
	a.enqueueWith(a.Meta.Brief, from, nil)
	a.mu.Unlock()
	h.holding.Store(true)
	h.save()
	a.changed()
}

func (h *Hub) releaseHeld() {
	h.slotMu.Lock()
	defer h.slotMu.Unlock()
	h.releaseAsked.Store(false)
	left, released := false, false
	for _, a := range h.Agents() {
		a.mu.Lock()
		held, on, repo := a.Meta.Held, a.Meta.Host, a.Meta.Repo
		a.mu.Unlock()
		if !held {
			continue
		}
		if h.slotFor(on, repo) != "" {
			left = true
			continue
		}
		a.mu.Lock()
		a.Meta.Held, a.claimed = false, true
		a.mu.Unlock()
		released = true
		go a.SendFrom("", "dispatcher")
	}
	h.holding.Store(left)
	if released {
		h.save()
	}
}

func (h *Hub) goalAgents(goal string) []*Agent {
	if goal == "" {
		return nil
	}
	var out []*Agent
	for _, a := range h.Agents() {
		a.mu.Lock()
		in := a.Meta.Goal == goal
		a.mu.Unlock()
		if in {
			out = append(out, a)
		}
	}
	return out
}

func (h *Hub) goalSpend(goal string) (spend, []string) {
	var s spend
	var unknown []string
	for _, a := range h.goalAgents(goal) {
		a.mu.Lock()
		snap := Status{Cost: a.Cost, CostUnknown: a.costUnknown}
		title := a.Meta.Title
		a.mu.Unlock()
		s.add(snap)
		if snap.CostUnknown {
			unknown = append(unknown, title)
		}
	}
	return s, unknown
}

type repoAt struct{ on, root string }

func (h *Hub) goalCap(goal string, repos ...repoAt) float64 {
	limit, _ := h.goalCapRead(h.readPolicy, goal, repos...)
	return limit
}

func (h *Hub) shownPolicy(on, root string) (policy, error) {
	return h.policies.shown(on, root, func() {
		for _, a := range h.Agents() {
			h.notify(a)
		}
	})
}

func (h *Hub) goalCapRead(read func(on, root string) (policy, error), goal string, repos ...repoAt) (float64, error) {
	limit := h.Settings().GoalCapUSD
	for _, a := range h.goalAgents(goal) {
		a.mu.Lock()
		repos = append(repos, repoAt{a.Meta.Host, a.Meta.Repo})
		a.mu.Unlock()
	}
	slices.SortFunc(repos, func(a, b repoAt) int { return cmp.Or(cmp.Compare(a.on, b.on), cmp.Compare(a.root, b.root)) })
	var unread error
	for _, r := range slices.Compact(repos) {
		p, err := read(r.on, r.root)
		if _, gone := hosts.get(r.on).(missingHost); gone {
			continue
		}
		if err != nil && unread == nil {
			unread = err
		}
		limit = tighter(limit, p.GoalCapUSD)
	}
	return limit, unread
}

func uncounted(titles []string) string {
	switch len(titles) {
	case 0:
		return ""
	case 1:
		return "1 session (" + titles[0] + ") reports no cost and is not counted"
	}
	return fmt.Sprintf("%d sessions (%s) report no cost and are not counted", len(titles), nameSome(titles, 3))
}

func (h *Hub) goalCapped(goal string, repos ...repoAt) (bool, string) {
	return h.goalCappedBy(h.readPolicy, goal, repos...)
}

func (h *Hub) goalCappedShown(goal string) (bool, string) {
	return h.goalCappedBy(h.shownPolicy, goal)
}

func (h *Hub) goalCappedBy(read func(on, root string) (policy, error), goal string, repos ...repoAt) (bool, string) {
	if goal == "" {
		return false, ""
	}
	limit, unread := h.goalCapRead(read, goal, repos...)
	if unread != nil {
		return true, fmt.Sprintf("a repo cap for %s cannot be read now: %v", goal, unread)
	}
	if limit <= 0 {
		return false, ""
	}
	s, unknown := h.goalSpend(goal)
	if s.known < limit {
		return false, ""
	}
	why := fmt.Sprintf("%s has spent $%.2f of its $%.2f cap", goal, s.known, limit)
	if u := uncounted(unknown); u != "" {
		why += "; " + u
	}
	return true, why
}

func (h *Hub) goalCapNote(goal string) string {
	limit := h.goalCap(goal)
	s, unknown := h.goalSpend(goal)
	var parts []string
	if limit > 0 {
		parts = append(parts, fmt.Sprintf("$%.2f spent, cap $%.2f", s.known, limit))
	}
	if u := uncounted(unknown); u != "" {
		parts = append(parts, u)
	}
	return strings.Join(parts, "; ")
}

func costLabel(s spend) string {
	if s.unknown() {
		return "Cost unknown"
	}
	return s.String()
}

func costTip(s spend) string {
	if s.unknowns {
		return "Some sessions, including every Codex and Gemini session, report no cost, so it is not counted here or against a goal cap"
	}
	return ""
}

func (f *focusView) pickMode(mode string) {
	a := f.a
	go func() {
		err := a.SetMode(mode)
		cur := a.meta().Mode
		f.v.s.Update(func() {
			if err != nil {
				f.say(err.Error())
			} else {
				f.say("")
			}
			f.showMode(cur)
			f.fitHead()
		})
	}()
}
