package main

import (
	"log"
	"path"
	"strings"
	"sync"
	"time"

	"switchboard/repo"
)

type shellCall struct {
	a    *Agent
	key  string
	cmd  string
	base string
	with map[*shellCall]bool
}

type checkout struct {
	mu    sync.Mutex
	tree  string
	seq   int
	next  int
	calls map[string]*shellCall
	taken time.Time
}

type sharedCheckouts struct {
	mu sync.Mutex
	of map[string]*checkout
}

func (h *Hub) checkoutOf(m Meta) *checkout {
	if h == nil || !canStage(m) {
		return nil
	}
	h.checkouts.mu.Lock()
	defer h.checkouts.mu.Unlock()
	k := m.Host + "\n" + m.Repo
	if h.checkouts.of == nil {
		h.checkouts.of = map[string]*checkout{}
	}
	if h.checkouts.of[k] == nil {
		h.checkouts.of[k] = &checkout{}
	}
	return h.checkouts.of[k]
}

func (c *checkout) bump() int {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.next++
	return c.next
}

func (c *checkout) settle(seq int, tree string, taken time.Time) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if tree != "" && seq > c.seq {
		c.tree, c.seq, c.taken = tree, seq, taken
	}
}

func (c *checkout) treeSince(t time.Time) string {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.taken.IsZero() || c.taken.Before(t) {
		return ""
	}
	return c.tree
}

func (a *Agent) sharedTree() string {
	a.mu.Lock()
	m, ended := a.Meta, a.toolEndAt
	a.mu.Unlock()
	c := a.hub.checkoutOf(m)
	if c == nil || ended.IsZero() {
		return ""
	}
	return c.treeSince(ended)
}

func (c *checkout) start(a *Agent, id, cmd string) *shellCall {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.calls == nil {
		c.calls = map[string]*shellCall{}
	}
	call := &shellCall{a: a, key: a.Meta.ID + "\n" + id, cmd: cmd, base: c.tree, with: map[*shellCall]bool{}}
	for _, o := range c.calls {
		call.with[o], o.with[call] = true, true
	}
	c.calls[call.key] = call
	return call
}

func (c *checkout) drop(a *Agent) {
	c.mu.Lock()
	defer c.mu.Unlock()
	for k, call := range c.calls {
		if call.a == a {
			c.forget(k, call)
		}
	}
}

func (c *checkout) forget(k string, call *shellCall) []*shellCall {
	var live []*shellCall
	for o := range call.with {
		if c.calls[o.key] == o && o.a != call.a {
			live = append(live, o)
		}
		delete(o.with, call)
	}
	delete(c.calls, k)
	return live
}

func (c *checkout) end(d repo.Direct, call *shellCall, cwd string, claimed func(a *Agent, top string, files map[string]*repo.Lines) repo.Claims) map[*Agent]map[string]*repo.Lines {
	seq := c.bump()
	began := time.Now()
	top, tree, err := d.Snapshot(cwd)
	c.mu.Lock()
	live := c.forget(call.key, call)
	c.mu.Unlock()
	if err != nil {
		log.Printf("shell snapshot %s: %v", call.a.Meta.Title, err)
		return nil
	}
	c.settle(seq, tree, began)
	if call.base == "" {
		return nil
	}
	files, err := d.LinesBetween(top, call.base, tree)
	if err != nil {
		log.Printf("shell diff %s: %v", call.a.Meta.Title, err)
		return nil
	}
	taken := claimed(call.a, top, files)
	out := map[*Agent]map[string]*repo.Lines{}
	for p, l := range files {
		var fresh repo.Claims
		for text := range l.Added {
			if t := taken.Files[p]; t == nil || !t.Added[text] {
				fresh.Add(p, '+', text)
			}
		}
		for text := range l.Removed {
			if t := taken.Files[p]; t == nil || !t.Removed[text] {
				fresh.Add(p, '-', text)
			}
		}
		if fresh.Files == nil {
			continue
		}
		for _, a := range owners(p, call, live) {
			if out[a] == nil {
				out[a] = map[string]*repo.Lines{}
			}
			out[a][p] = fresh.Files[p]
		}
	}
	return out
}

func owners(p string, call *shellCall, live []*shellCall) []*Agent {
	all := []*shellCall{call}
	for _, o := range live {
		if o.a != call.a {
			all = append(all, o)
		}
	}
	var named []*shellCall
	for _, o := range all {
		if strings.Contains(o.cmd, p) || strings.Contains(o.cmd, path.Base(p)) {
			named = append(named, o)
		}
	}
	if len(named) > 0 && len(named) < len(all) {
		all = named
	}
	seen := map[*Agent]bool{}
	var out []*Agent
	for _, o := range all {
		if !seen[o.a] {
			seen[o.a] = true
			out = append(out, o.a)
		}
	}
	return out
}

func (a *Agent) shellStart(id, cmd string) {
	if a.replaying || a.hub == nil || a == a.hub.Dispatcher {
		return
	}
	if c := a.hub.checkoutOf(a.Meta); c != nil {
		c.start(a, id, cmd)
	}
}

func (a *Agent) ShellCommand(id, cmd string) {
	if c := a.hub.checkoutOf(a.Meta); c != nil && !a.replaying {
		c.mu.Lock()
		if call := c.calls[a.Meta.ID+"\n"+id]; call != nil {
			call.cmd = cmd
		}
		c.mu.Unlock()
	}
}

func (a *Agent) shellEnd(id string) {
	if a.replaying || a.hub == nil {
		return
	}
	c := a.hub.checkoutOf(a.Meta)
	if c == nil {
		return
	}
	c.mu.Lock()
	call := c.calls[a.Meta.ID+"\n"+id]
	c.mu.Unlock()
	if call == nil {
		return
	}
	on, cwd := a.Meta.Host, a.Meta.Cwd
	go func() {
		claims := c.end(repo.Direct{H: hosts.get(on)}, call, cwd, a.hub.claimedByOthers)
		for b, files := range claims {
			b.claimShell(files)
		}
	}()
}

func (h *Hub) claimedByOthers(a *Agent, top string, files map[string]*repo.Lines) repo.Claims {
	m := a.meta()
	var taken repo.Claims
	for _, b := range h.Agents() {
		if b == a || b == h.Dispatcher {
			continue
		}
		b.mu.Lock()
		if b.Meta.Host == m.Host && b.Meta.Repo == m.Repo {
			takeClaimed(&taken, m.Host, top, files, b.files.claims.Files)
			takeClaimed(&taken, m.Host, top, files, b.files.shell)
		}
		b.mu.Unlock()
	}
	return taken
}

func takeClaimed(taken *repo.Claims, on, top string, files, claimed map[string]*repo.Lines) {
	for p, have := range claimed {
		rel, ok := relOn(on, top, p)
		l := files[rel]
		if !ok || l == nil || have == nil {
			continue
		}
		for text := range l.Added {
			if have.Added[text] {
				taken.Add(rel, '+', text)
			}
		}
		for text := range l.Removed {
			if have.Removed[text] {
				taken.Add(rel, '-', text)
			}
		}
	}
}

func (a *Agent) shellDrop() {
	if c := a.hub.checkoutOf(a.Meta); c != nil {
		c.drop(a)
	}
}
