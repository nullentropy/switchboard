package main

import (
	"bytes"
	"io"
	"slices"
	"switchboard/host"
	"switchboard/repo"
	"sync"
	"time"
)

type changes struct {
	on             string
	stale          bool
	files          []repo.FileDiff
	top, base      string
	from, tree     string
	notes          []placedNote
	added, deleted int
	noGit          bool
	err            string
	took           time.Duration
	same           bool
}

func firstCheckpoint(checkpoints []string) string { return repo.FirstCheckpoint(checkpoints) }

const patchCap = 32 << 20

func markCut(files []repo.FileDiff, cut bool) {
	if cut && len(files) > 0 {
		files[len(files)-1].TooLarge = true
	}
}

func computeChanges(on, dir string, checkpoints []string, lim repo.DiffLimits, known repo.Known) changes {
	var files []repo.FileDiff
	var p repo.Patch
	var err error
	if d, ok := opsOn(on).(repo.Direct); ok && on == "" {
		p, err = d.ChangesStream(dir, checkpoints, known, func(r io.Reader) { files = repo.ParsePatch(r, lim) })
	} else {
		p, err = opsOn(on).Changes(dir, checkpoints, patchCap)
		if err == nil && p.From != "" {
			files = repo.ParsePatch(bytes.NewReader(p.Text), lim)
			markCut(files, p.Cut)
		}
	}
	switch {
	case p.NoGit:
		return changes{noGit: true}
	case err != nil:
		return changes{on: on, err: err.Error()}
	case p.From == "":
		return changes{on: on}
	case p.Same:
		return changes{on: on, same: true}
	}
	c := changes{on: on, files: files, top: p.Top, base: p.Base, from: p.From, tree: p.Tree, took: p.Took}
	for _, f := range files {
		c.added += f.Added
		c.deleted += f.Deleted
	}
	return c
}

type changeState struct {
	c       changes
	base    string
	have    bool
	running bool
	again   bool
}

type heldChanges struct {
	mu     sync.Mutex
	of     map[*Agent]*changeState
	timers map[*Agent]*time.Timer
}

var changeSlots = make(chan struct{}, 2)

const changeDelay = 400 * time.Millisecond

func (h *Hub) changesSoon(a *Agent) {
	if h == nil || a == nil || a == h.Dispatcher {
		return
	}
	h.changes.mu.Lock()
	defer h.changes.mu.Unlock()
	if h.changes.timers[a] != nil {
		return
	}
	if h.changes.timers == nil {
		h.changes.timers = map[*Agent]*time.Timer{}
	}
	h.changes.timers[a] = time.AfterFunc(changeDelay, func() {
		h.changes.mu.Lock()
		delete(h.changes.timers, a)
		h.changes.mu.Unlock()
		h.refreshChanges(a)
	})
}

func sessionBase(a *Agent) string {
	a.mu.Lock()
	defer a.mu.Unlock()
	return firstCheckpoint(a.Meta.Checkpoints)
}

func (h *Hub) changesOf(a *Agent) (changes, bool) {
	a.mu.Lock()
	base, notes := firstCheckpoint(a.Meta.Checkpoints), a.Meta.Notes
	a.mu.Unlock()
	h.changes.mu.Lock()
	st := h.changes.of[a]
	if st == nil || !st.have || st.base != base {
		h.changes.mu.Unlock()
		return changes{}, false
	}
	c := st.c
	h.changes.mu.Unlock()
	c.notes = slices.DeleteFunc(slices.Clone(c.notes), func(p placedNote) bool {
		return !slices.ContainsFunc(notes, func(n Note) bool { return n.ID == p.ID })
	})
	return c, true
}

func (h *Hub) ensureChanges(a *Agent) {
	base := sessionBase(a)
	h.changes.mu.Lock()
	st := h.changes.of[a]
	known := st != nil && (st.have && st.base == base || st.running)
	h.changes.mu.Unlock()
	if !known {
		h.refreshChanges(a)
	}
}

func (h *Hub) refreshChanges(a *Agent) {
	if h == nil || a == nil || a == h.Dispatcher {
		return
	}
	h.changes.mu.Lock()
	st := h.changes.of[a]
	if st == nil {
		st = &changeState{}
		if h.changes.of == nil {
			h.changes.of = map[*Agent]*changeState{}
		}
		h.changes.of[a] = st
	}
	if st.running {
		st.again = true
		h.changes.mu.Unlock()
		return
	}
	if !h.chores.enter() {
		h.changes.mu.Unlock()
		return
	}
	st.running = true
	h.changes.mu.Unlock()
	go func() {
		defer h.chores.leave()
		for {
			c := h.computeFor(a)
			h.changes.mu.Lock()
			st.c, st.have, st.base = c, true, c.base
			again := st.again
			st.again, st.running = false, again
			h.changes.mu.Unlock()
			h.each(func(v *View) { v.s.Update(func() { v.changesReady(a) }) })
			if !again {
				return
			}
		}
	}()
}

func (h *Hub) computeFor(a *Agent) changes {
	a.mu.Lock()
	on, dir, cps, notes := a.Meta.Host, a.Meta.Cwd, slices.Clone(a.Meta.Checkpoints), a.Meta.Notes
	a.mu.Unlock()
	if on != "" && hostState(on) != host.Connected {
		h.changes.mu.Lock()
		st := h.changes.of[a]
		h.changes.mu.Unlock()
		if st != nil && st.have && st.c.err == "" && !st.c.noGit {
			c := st.c
			c.stale = true
			return c
		}
	}
	var known repo.Known
	var held changes
	h.changes.mu.Lock()
	if st := h.changes.of[a]; st != nil && st.have && st.c.err == "" && !st.c.noGit && !st.c.stale && st.c.tree != "" {
		held = st.c
		known.From, known.Have = held.from, held.tree
	}
	h.changes.mu.Unlock()
	if on == "" {
		known.Tree = a.sharedTree()
	}
	changeSlots <- struct{}{}
	c := computeChanges(on, dir, cps, repo.ChangeLimits, known)
	<-changeSlots
	if c.same {
		c = held
	}
	c.base = firstCheckpoint(cps)
	c = h.settleNotes(a, notes, c)
	h.settleTalks(a, c)
	return c
}

func (h *Hub) forgetChanges(a *Agent) {
	h.changes.mu.Lock()
	if t := h.changes.timers[a]; t != nil {
		t.Stop()
		delete(h.changes.timers, a)
	}
	delete(h.changes.of, a)
	h.changes.mu.Unlock()
}
