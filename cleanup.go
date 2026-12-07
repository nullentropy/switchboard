package main

import (
	"fmt"
	"maps"
	"slices"
	"strconv"
	"strings"
	"time"

	caution "github.com/nullentropy/caution"
)

type cleanSession struct {
	a           *Agent
	title, goal string
	finished    bool
	open        string
}

type cleanPlan struct {
	goals    []string
	sessions []cleanSession
	kept     []cleanSession
}

func (p cleanPlan) any() bool { return len(p.goals)+len(p.sessions) > 0 }

func planCleanup(list []cleanSession) cleanPlan {
	var p cleanPlan
	byGoal := map[string][]cleanSession{}
	for _, s := range list {
		if s.goal != "" {
			byGoal[s.goal] = append(byGoal[s.goal], s)
		} else if s.finished && s.open != "" {
			p.kept = append(p.kept, s)
		} else if s.finished {
			p.sessions = append(p.sessions, s)
		}
	}
	for _, g := range slices.Sorted(maps.Keys(byGoal)) {
		var unsaved []cleanSession
		done := true
		for _, s := range byGoal[g] {
			done = done && s.finished
			if s.open != "" {
				unsaved = append(unsaved, s)
			}
		}
		switch {
		case !done:
		case len(unsaved) > 0:
			p.kept = append(p.kept, unsaved...)
		default:
			p.goals = append(p.goals, g)
		}
	}
	byTitle := func(a, b cleanSession) int { return strings.Compare(a.title, b.title) }
	slices.SortFunc(p.sessions, byTitle)
	slices.SortFunc(p.kept, byTitle)
	return p
}

func (p cleanPlan) tip() string {
	var lines []string
	if len(p.goals) > 0 {
		lines = append(lines, "Close "+andList(p.goals)+" and remove "+map[bool]string{true: "its", false: "their"}[len(p.goals) == 1]+" sessions.")
	}
	if len(p.sessions) > 0 {
		var titles []string
		for _, s := range p.sessions {
			titles = append(titles, s.title)
		}
		lines = append(lines, "Remove "+andList(titles)+".")
	}
	if len(p.kept) > 0 {
		var details []string
		for _, s := range p.kept {
			details = append(details, s.title+" has "+s.open)
		}
		lines = append(lines, "Left alone because of unsaved work: "+strings.Join(details, "; ")+".")
	}
	return strings.Join(lines, " ")
}

func keptReason(open string) string {
	if strings.Contains(open, "could not check") {
		return "could not be checked"
	}
	var reasons []string
	for _, k := range [][2]string{{"uncommitted", "uncommitted changes"}, {"unpushed", "unpushed commits"}, {"not merged", "unmerged commits"}, {"git-ignored", "ignored files"}} {
		if strings.Contains(open, k[0]) {
			reasons = append(reasons, k[1])
		}
	}
	if len(reasons) == 0 {
		return "unsaved work"
	}
	return andList(reasons)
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

// interrupted is not finished because a restart marks every mid-turn session interrupted
func finished(s State) bool {
	switch s {
	case Done, Ended, Failed:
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
	busy := map[string]bool{}
	for _, a := range h.Agents() {
		if a == h.Dispatcher {
			continue
		}
		s := a.Snapshot()
		list = append(list, cleanSession{a: a, title: s.Meta.Title, goal: s.Meta.Goal, finished: finished(s.State)})
		busy[s.Meta.Goal] = busy[s.Meta.Goal] || !finished(s.State)
	}
	for i, s := range list {
		if s.finished && (s.goal == "" || !busy[s.goal]) {
			list[i].open = h.openWork(s.a)
		}
	}
	return planCleanup(list)
}

func (h *Hub) cleanWall() string {
	p := h.cleanupPlan()
	n := 0
	for _, g := range p.goals {
		n += h.RemoveGoal(g, true, true)
	}
	for _, s := range p.sessions {
		m := s.a.Snapshot().Meta
		drop := false
		if m.Worktree != "" {
			left, err := worktreeLeftovers(m)
			drop = err == nil && left == ""
		}
		h.Remove(s.a, drop)
		n++
	}
	return p.result(n)
}

const keptListMax = 6

func (p cleanPlan) result(removed int) string {
	var head string
	switch {
	case removed > 0 && len(p.kept) > 0:
		head = "Cleared " + plural(removed, "session") + ", " + strconv.Itoa(len(p.kept)) + " kept."
	case removed > 0:
		head = "Cleared " + plural(removed, "session") + "."
	case len(p.kept) > 0:
		head = "Nothing cleared, " + strconv.Itoa(len(p.kept)) + " kept."
	default:
		head = "Nothing to clean up."
	}
	lines := []string{head}
	for i, s := range p.kept {
		if i == keptListMax {
			lines = append(lines, "and "+strconv.Itoa(len(p.kept)-i)+" more")
			break
		}
		lines = append(lines, s.title+": "+keptReason(s.open))
	}
	return strings.Join(lines, "\n")
}

func (v *View) cleanUp() {
	if v.cleanBusy {
		return
	}
	v.cleanBusy = true
	v.drawClean()
	go func() {
		msg := v.hub.cleanWall()
		v.s.Update(func() {
			v.cleanBusy = false
			v.drawClean()
			v.checkCleanup(false)
			v.toast(msg)
		})
	}()
}

const cleanIconW = 28.0

func (v *View) buildClean() {
	v.cleanIcon = newMark(v.set, nil, icBroom, 14, "$inkDim")
	v.cleanIcon.box.Anchor(caution.A{CenterX: px(0), CenterY: px(0)})
	v.cleanPick = caution.Glass().HoverFill("$hover").Anchor(fill()).OnPick(func(_, _ float64, _ *caution.Node) { v.cleanUp() })
	v.cleanBtn = caution.Panel().W(cleanIconW).H(cleanIconW).Radius(7).Bg("$panelAlt").Border("$edgeSoft", 1).Kids(v.cleanIcon.box, v.cleanPick)
	v.drawClean()
}

func (v *View) drawClean() {
	if v.cleanPick == nil {
		return
	}
	if v.cleanBusy {
		v.cleanIcon.set(v.set, icLoader, "$stWork")
		v.cleanPick.Tip("Cleaning up…")
	} else {
		v.cleanIcon.set(v.set, icBroom, "$inkDim")
		v.cleanPick.Tip(v.clean.tip())
	}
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
			v.drawClean()
			v.fitHeader()
			v.checkCleanup(false)
		})
	}()
}
