package main

import (
	"fmt"
	"maps"
	"slices"
	"strings"
	"time"
)

type cleanSession struct {
	title, goal string
	finished    bool
	open        string
}

type cleanPlan struct {
	goals    []string
	sessions []string
	held     []string
}

func (p cleanPlan) any() bool { return len(p.goals)+len(p.sessions) > 0 }

func planCleanup(list []cleanSession) cleanPlan {
	var p cleanPlan
	byGoal := map[string][]cleanSession{}
	for _, s := range list {
		if s.goal != "" {
			byGoal[s.goal] = append(byGoal[s.goal], s)
		} else if s.finished {
			p.sessions = append(p.sessions, s.title)
		}
	}
	for _, g := range slices.Sorted(maps.Keys(byGoal)) {
		var open []string
		done := true
		for _, s := range byGoal[g] {
			done = done && s.finished
			if s.open != "" {
				open = append(open, s.title+" has "+s.open)
			}
		}
		switch {
		case !done:
		case len(open) > 0:
			p.held = append(p.held, g+": "+strings.Join(open, ", "))
		default:
			p.goals = append(p.goals, g)
		}
	}
	slices.Sort(p.sessions)
	return p
}

func (p cleanPlan) tip() string {
	var lines []string
	if len(p.goals) > 0 {
		lines = append(lines, "Close "+andList(p.goals)+" and remove "+map[bool]string{true: "its", false: "their"}[len(p.goals) == 1]+" sessions.")
	}
	if len(p.sessions) > 0 {
		lines = append(lines, "Remove "+andList(p.sessions)+".")
	}
	if len(p.held) > 0 {
		lines = append(lines, "Left alone because of unsaved work: "+strings.Join(p.held, "; ")+".")
	}
	return strings.Join(lines, " ")
}

func (p cleanPlan) ask() string {
	var parts []string
	if len(p.goals) > 0 {
		parts = append(parts, "close the goals "+andList(p.goals)+" and stop and remove their sessions")
	}
	if len(p.sessions) > 0 {
		parts = append(parts, "stop and remove the finished sessions "+andList(p.sessions))
	}
	return "Clean up the wall: " + strings.Join(parts, ", and ") + ". Leave every other session and goal alone."
}

func andList(xs []string) string {
	switch len(xs) {
	case 0:
		return ""
	case 1:
		return xs[0]
	}
	return strings.Join(xs[:len(xs)-1], ", ") + " and " + xs[len(xs)-1]
}

func finished(s State) bool {
	switch groupOf(s) {
	case "done", "fail", "int", "idle":
		return true
	}
	return false
}

func (h *Hub) openWork(a *Agent) string {
	if a.Snapshot().Meta.Repo == "" {
		return ""
	}
	w := h.work(a)
	if w.Err != "" {
		return "work Switchboard could not check"
	}
	m := a.Snapshot().Meta
	files := w.Files
	if m.Worktree == "" {
		files = ownFiles(files, a.changedFiles())
	}
	var parts []string
	n := 0
	for _, f := range files {
		if f.Status != "committed" {
			n++
		}
	}
	if n > 0 {
		parts = append(parts, plural(n, "uncommitted file"))
	}
	if w.Left != "" {
		parts = append(parts, w.Left)
	}
	if m.Worktree == "" && len(files) > 0 {
		if c := unpushed(m, files); c > 0 {
			parts = append(parts, plural(c, "unpushed commit"))
		}
	}
	return strings.Join(parts, " and ")
}

// A shared checkout's work list includes every change since the session began,
// most of them made by other sessions or by hand.
func ownFiles(files []fileWork, mine map[string]bool) []fileWork {
	var out []fileWork
	for _, f := range files {
		if mine[f.Path] {
			out = append(out, f)
		}
	}
	return out
}

func unpushed(m Meta, files []fileWork) int {
	base := firstCheckpoint(m.Checkpoints)
	if base == "" {
		return 0
	}
	args := []string{"rev-list", "--count", "HEAD", "^" + base, "--not", "--remotes", "--"}
	for _, f := range files {
		args = append(args, f.Path)
	}
	top, err := metaOps(m).Top(m.Cwd)
	if err != nil {
		return 0
	}
	out, err := metaOps(m).Git(top, nil, args...)
	if err != nil {
		return 0
	}
	var c int
	fmt.Sscan(out, &c)
	return c
}

func (h *Hub) cleanupPlan() cleanPlan {
	var list []cleanSession
	var agents []*Agent
	busy := map[string]bool{}
	for _, a := range h.Agents() {
		if a == h.Dispatcher {
			continue
		}
		s := a.Snapshot()
		list = append(list, cleanSession{title: s.Meta.Title, goal: s.Meta.Goal, finished: finished(s.State)})
		agents = append(agents, a)
		busy[s.Meta.Goal] = busy[s.Meta.Goal] || !finished(s.State)
	}
	for i, a := range agents {
		if g := list[i].goal; g != "" && !busy[g] {
			list[i].open = h.openWork(a)
		}
	}
	return planCleanup(list)
}

const cleanRecheck = time.Minute

func (v *View) checkCleanup(timed bool) {
	var key strings.Builder
	for _, a := range v.order {
		if t := v.tiles[a]; t != nil {
			fmt.Fprintf(&key, "%s\x00%s\x00%v\x00", t.snap.Meta.ID, t.snap.Meta.Goal, finished(t.state))
		}
	}
	stale := strings.Contains(key.String(), "true") && time.Since(v.cleanAt) > cleanRecheck
	if v.cleaning || key.String() == v.cleanKey && !stale || timed && !stale {
		return
	}
	v.cleanKey, v.cleaning, v.cleanAt = key.String(), true, time.Now()
	go func() {
		p := v.hub.cleanupPlan()
		v.s.Update(func() {
			v.cleaning = false
			v.clean, v.cleanable = p, p.any()
			v.cleanBtn.Tip(p.tip())
			v.fitHeader()
			v.checkCleanup(false)
		})
	}()
}
