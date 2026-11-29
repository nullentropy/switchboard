package main

import (
	"context"
	"fmt"
	"slices"
	"strings"
)

var modeRank = map[string]int{"plan": 0, "default": 1, "acceptEdits": 2, "auto": 3, "bypassPermissions": 4}

var dispatcherModes = []string{"default", "acceptEdits", "auto", "plan"}

func checkDispatcherMode(mode string) error {
	switch {
	case mode == "bypassPermissions":
		return fmt.Errorf("the dispatcher cannot start a session with bypassPermissions; ask the user to start it themselves")
	case mode != "" && !slices.Contains(dispatcherModes, mode):
		return fmt.Errorf("unknown permission_mode %q; use default, acceptEdits, auto or plan, or leave it out for the user's default", mode)
	}
	return nil
}

func (h *Hub) knownFolder(dir string) bool {
	roots := []string{h.Settings().LastCwd}
	for _, a := range h.Agents() {
		m := a.Snapshot().Meta
		roots = append(roots, m.Cwd, m.Repo, m.Worktree)
	}
	return slices.ContainsFunc(roots, func(r string) bool { return r != "" && within(r, dir) })
}

func (h *Hub) startReasons(dir, mode string) []string {
	var why []string
	def := h.Settings().Mode
	if def == "" {
		def = "default"
	}
	if modeRank[mode] > modeRank[def] || mode == "bypassPermissions" {
		why = append(why, fmt.Sprintf("%s is above your default mode, %s", mode, def))
	}
	if !h.knownFolder(dir) {
		why = append(why, dir+" is outside the repos of sessions on the wall")
	}
	return why
}

func (h *Hub) approveStart(ctx context.Context, provider, dir, mode string) error {
	why := h.startReasons(dir, mode)
	if len(why) == 0 {
		return nil
	}
	summary := fmt.Sprintf("%s in %s, mode %s: %s", providerName(provider), dir, mode, strings.Join(why, "; "))
	input := map[string]any{"agent": providerName(provider), "folder": dir, "permission_mode": mode}
	allowed, err := h.Dispatcher.askUser(ctx, "start_session", summary, input)
	if err != nil {
		return err
	}
	if !allowed {
		return fmt.Errorf("the user declined starting a session (%s); do not try again unless the user asks", summary)
	}
	return nil
}

func (a *Agent) askUser(ctx context.Context, tool, summary string, input map[string]any) (bool, error) {
	answer := make(chan bool, 1)
	p := &Pending{ReqID: newID(), Tool: tool, Summary: summary, Input: input, decide: func(ok bool) { answer <- ok }}
	a.event(func() bool {
		a.Pending = append(a.Pending, p)
		return true
	})
	select {
	case ok := <-answer:
		return ok, nil
	case <-ctx.Done():
		a.mu.Lock()
		if i := slices.Index(a.Pending, p); i >= 0 {
			a.Pending = slices.Delete(a.Pending, i, i+1)
		}
		if len(a.Pending) == 0 && a.State == NeedsYou {
			a.State = Working
			a.Activity = "Thinking"
		}
		a.mu.Unlock()
		a.changed()
		return false, fmt.Errorf("the start was cancelled before the user answered")
	}
}
