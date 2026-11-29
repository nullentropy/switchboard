package main

import (
	"cmp"
	"fmt"
	"maps"
	"path/filepath"
	"slices"
	"strings"

	caution "github.com/nullentropy/caution"
)

type overlap struct{ Path, With string }

func (a *Agent) liveFiles() (repo, title string, files map[string]bool) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.State == Stopped || a.Meta.Repo == "" {
		return "", "", nil
	}
	files = map[string]bool{}
	for p := range a.Meta.Touched {
		files[p] = true
	}
	top := cmp.Or(a.Meta.Worktree, a.Meta.Repo)
	for p := range a.edited {
		if !filepath.IsAbs(p) {
			p = filepath.Join(a.Meta.Cwd, p)
		}
		if rel, err := filepath.Rel(top, p); err == nil && !strings.HasPrefix(rel, "..") {
			files[filepath.ToSlash(rel)] = true
		}
	}
	return a.Meta.Repo, a.Meta.Title, files
}

func (h *Hub) overlaps(a *Agent) []overlap {
	repo, _, mine := a.liveFiles()
	if len(mine) == 0 {
		return nil
	}
	var out []overlap
	for _, b := range h.Agents() {
		if b == a {
			continue
		}
		r, title, theirs := b.liveFiles()
		if r != repo {
			continue
		}
		for p := range theirs {
			if mine[p] {
				out = append(out, overlap{Path: p, With: title})
			}
		}
	}
	slices.SortFunc(out, func(x, y overlap) int {
		return cmp.Or(strings.Compare(x.Path, y.Path), strings.Compare(x.With, y.With))
	})
	return out
}

func (h *Hub) touchedChanged(a *Agent) {
	a.mu.Lock()
	repo := a.Meta.Repo
	a.mu.Unlock()
	for _, b := range h.Agents() {
		b.mu.Lock()
		same := b != a && repo != "" && b.Meta.Repo == repo
		b.mu.Unlock()
		if same {
			h.notify(b)
		}
	}
}

func overlapTip(list []overlap) string {
	by := map[string][]string{}
	for _, o := range list {
		by[o.With] = append(by[o.With], o.Path)
	}
	var lines []string
	for _, who := range slices.Sorted(maps.Keys(by)) {
		lines = append(lines, fmt.Sprintf("Also edited by %s: %s", who, nameSome(by[who], 4)))
	}
	return strings.Join(lines, "\n")
}

type tileFlag struct{ glyph, color, tip string }

func (h *Hub) sessionFlags(a *Agent, s Snapshot, brief bool) []tileFlag {
	var out []tileFlag
	if list := h.overlaps(a); len(list) > 0 {
		out = append(out, tileFlag{icLayers, "$stNeed", overlapTip(list)})
	}
	if len(s.Conflicts) > 0 {
		out = append(out, tileFlag{icAlert, "$stFail", fmt.Sprintf("Merging %s into %s would conflict in %s", s.Meta.WorkBranch, filepath.Base(s.Meta.Repo), nameSome(s.Conflicts, 4))})
	}
	if capped, why := h.goalCapped(s.Meta.Goal); capped {
		out = append(out, tileFlag{icZap, "$stNeed", "Goal cap reached: " + why + ". The dispatcher cannot start or message sessions in it; your own messages still go through."})
	}
	if brief && s.Meta.Brief != "" {
		out = append(out, tileFlag{icBot, "$inkFaint", s.Meta.Brief})
	}
	return out
}

type flagRow struct {
	box *caution.Node
	key string
}

func newFlagRow() *flagRow { return &flagRow{box: caution.HStack().Gap(6).Align("center")} }

func (r *flagRow) set(fs []tileFlag) {
	var key strings.Builder
	for _, f := range fs {
		key.WriteString(f.glyph + f.color + f.tip + "\x00")
	}
	if key.String() == r.key {
		return
	}
	r.key = key.String()
	r.box.Clear()
	for _, f := range fs {
		r.box.Add(icon(f.glyph, 13, f.color).Tip(f.tip))
	}
}
