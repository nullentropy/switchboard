package main

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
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
	archive  bool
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
	verb := map[bool]string{true: "archive", false: "remove"}[p.archive]
	var lines []string
	if len(p.goals) > 0 {
		lines = append(lines, "Close "+andList(p.goals)+" and "+verb+" "+map[bool]string{true: "its", false: "their"}[len(p.goals) == 1]+" sessions.")
	}
	if len(p.sessions) > 0 {
		var titles []string
		for _, s := range p.sessions {
			titles = append(titles, s.title)
		}
		lines = append(lines, strings.ToUpper(verb[:1])+verb[1:]+" "+andList(titles)+".")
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
	for _, k := range [][2]string{{"uncommitted", "uncommitted changes"}, {"not merged", "unmerged commits"}, {"git-ignored", "ignored files"}} {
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
	m := a.Snapshot().Meta
	if m.Repo == "" {
		return ""
	}
	w := h.work(a)
	if w.Err != "" {
		if m.Worktree == "" && folderGone(m) {
			return ""
		}
		return "work Switchboard could not check"
	}
	files := w.Files
	if m.Worktree == "" {
		files = ownFiles(files, a.changedFiles())
	}
	var parts []string
	n := 0
	for _, f := range files {
		if f.Status == "uncommitted" {
			n++
		}
	}
	if n > 0 {
		parts = append(parts, plural(n, "uncommitted file"))
	}
	if w.Left != "" {
		parts = append(parts, w.Left)
	}
	return strings.Join(parts, " and ")
}

func folderGone(m Meta) bool {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	_, err := hosts.get(m.Host).Stat(ctx, m.Cwd)
	return errors.Is(err, fs.ErrNotExist)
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

func (h *Hub) cleanupPlan() cleanPlan {
	archive := h.Settings().cleanArchives()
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
		if !archive && s.finished && (s.goal == "" || !busy[s.goal]) {
			list[i].open = h.openWork(s.a)
		}
	}
	p := planCleanup(list)
	p.archive = archive
	return p
}

func (h *Hub) cleanWall() string {
	p := h.cleanupPlan()
	n, waiting := 0, 0
	for _, g := range p.goals {
		if p.archive {
			n += h.ArchiveGoal(g, true)
		} else {
			n += h.RemoveGoal(g, true, true)
		}
		waiting += len(h.goalSessions(g))
	}
	for _, s := range p.sessions {
		if p.archive {
			if h.archiveInBulk(s.a) {
				n++
			} else {
				waiting++
			}
			continue
		}
		m := s.a.Snapshot().Meta
		drop := false
		if m.Worktree != "" {
			left, err := worktreeLeftovers(m)
			drop = err == nil && left == ""
		}
		if h.removeInBulk(s.a, drop) {
			n++
		} else {
			waiting++
		}
	}
	return p.result(n, waiting)
}

const keptListMax = 6

func (p cleanPlan) result(removed, reflecting int) string {
	kept := len(p.kept)
	leaves := func(more string) string {
		if reflecting == 1 {
			return "1" + more + " leaves once it reflects"
		}
		return strconv.Itoa(reflecting) + more + " leave once they reflect"
	}
	done := "Cleared "
	if p.archive {
		done = "Archived "
	}
	var head string
	switch {
	case removed > 0 && kept > 0 && reflecting > 0:
		head = done + plural(removed, "session") + ", kept " + strconv.Itoa(kept) + ", and " + leaves(" more") + "."
	case removed > 0 && kept > 0:
		head = done + plural(removed, "session") + " and kept " + strconv.Itoa(kept) + "."
	case removed > 0 && reflecting > 0:
		head = done + plural(removed, "session") + ", and " + leaves(" more") + "."
	case removed > 0:
		head = done + plural(removed, "session") + "."
	case kept > 0 && reflecting > 0:
		head = "Kept " + plural(kept, "session") + ", and " + leaves("") + "."
	case kept > 0:
		head = "Kept " + plural(kept, "session") + " and cleared none."
	case reflecting > 0:
		head = leaveAfterReflecting(reflecting)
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
			// timed from the end, so a pass longer than cleanRecheck does not start the next one at once
			v.cleaning, v.cleanAt = false, time.Now()
			v.clean, v.cleanable = p, p.any()
			v.drawClean()
			v.fitHeader()
			v.checkCleanup(false)
		})
	}()
}
