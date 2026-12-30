package main

import (
	"cmp"
	"fmt"
	"maps"
	"math"
	"path/filepath"
	"slices"
	"strings"
	"sync"

	caution "github.com/nullentropy/caution"
)

type overlap struct{ Path, With string }

type liveSet struct {
	rev                  int
	host, repo, top, cwd string
	key                  string
	files                map[string]bool
	seq                  int
}

func editing(s State) bool {
	switch s {
	case Starting, Working, NeedsYou, Waiting, Background:
		return true
	}
	return false
}

func (a *Agent) editingFlipped() bool {
	a.mu.Lock()
	defer a.mu.Unlock()
	on := editing(a.State)
	flipped := on != a.files.editing
	a.files.editing = on
	return flipped
}

func (a *Agent) liveFiles() (repo, title string, files map[string]bool, seq int, busy bool) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.State == Ended || a.Meta.Repo == "" {
		return "", "", nil, 0, false
	}
	top := cmp.Or(a.Meta.Worktree, a.Meta.Repo)
	l := &a.files.live
	if l.files == nil || l.rev != a.files.rev || l.host != a.Meta.Host || l.repo != a.Meta.Repo || l.top != top || l.cwd != a.Meta.Cwd {
		*l = liveSet{rev: a.files.rev, host: a.Meta.Host, repo: a.Meta.Repo, top: top, cwd: a.Meta.Cwd,
			key: a.Meta.Host + "\x00" + a.Meta.Repo, files: a.filesFrom(fromTouched|fromEdits, top), seq: l.seq + 1}
	}
	return l.key, a.Meta.Title, l.files, l.seq, editing(a.State)
}

type overlapPeer struct {
	a     *Agent
	seq   int
	title string
}

type overlapMemo struct {
	mu    sync.Mutex
	known bool
	mine  int
	peers []overlapPeer
	list  []overlap
	tip   string
}

func (h *Hub) overlaps(a *Agent) []overlap {
	repo, _, mine, seq, _ := a.liveFiles()
	if len(mine) == 0 {
		return nil
	}
	var peers []overlapPeer
	var sets []map[string]bool
	for _, b := range h.Agents() {
		if b == a {
			continue
		}
		r, title, theirs, theirSeq, busy := b.liveFiles()
		if r != repo || len(theirs) == 0 || !busy {
			continue
		}
		peers = append(peers, overlapPeer{b, theirSeq, title})
		sets = append(sets, theirs)
	}
	m := &a.files.overlaps
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.known && m.mine == seq && slices.Equal(m.peers, peers) {
		return m.list
	}
	var out []overlap
	for i, theirs := range sets {
		for p := range theirs {
			if mine[p] {
				out = append(out, overlap{Path: p, With: peers[i].title})
			}
		}
	}
	slices.SortFunc(out, func(x, y overlap) int {
		return cmp.Or(strings.Compare(x.Path, y.Path), strings.Compare(x.With, y.With))
	})
	m.known, m.mine, m.peers, m.list, m.tip = true, seq, peers, out, ""
	return out
}

func (h *Hub) overlapNote(a *Agent) string {
	if len(h.overlaps(a)) == 0 {
		return ""
	}
	m := &a.files.overlaps
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.tip == "" {
		m.tip = overlapTip(m.list)
	}
	return m.tip
}

func (h *Hub) touchedChanged(a *Agent) {
	a.mu.Lock()
	on, repo := a.Meta.Host, a.Meta.Repo
	a.mu.Unlock()
	for _, b := range h.Agents() {
		b.mu.Lock()
		same := b != a && repo != "" && b.Meta.Host == on && b.Meta.Repo == repo
		b.mu.Unlock()
		if same {
			h.notify(b)
		}
	}
}

func overlapTip(list []overlap) string {
	byWho, byPath := map[string][]string{}, map[string][]string{}
	for _, o := range list {
		byWho[o.With] = append(byWho[o.With], o.Path)
		byPath[o.Path] = append(byPath[o.Path], o.With)
	}
	by := byWho
	if len(byPath) < len(byWho) {
		by = byPath
	}
	lines := []string{"Also edited by"}
	for _, k := range slices.Sorted(maps.Keys(by)) {
		lines = append(lines, k+" · "+nameSome(by[k], 4))
	}
	return strings.Join(lines, "\n")
}

func conflictTip(into string, files []string) string {
	lines := []string{"Conflicts with " + into + " in " + plural(len(files), "file")}
	shown := files
	if len(files) > 8 {
		shown = files[:7]
	}
	cut := 0
	if len(files) > 1 {
		cut = len(sharedDir(files))
	}
	for _, f := range shown {
		lines = append(lines, f[cut:])
	}
	if len(shown) < len(files) {
		lines = append(lines, fmt.Sprintf("and %d more", len(files)-len(shown)))
	}
	return strings.Join(lines, "\n")
}

func sharedDir(paths []string) string {
	pre := paths[0]
	for _, p := range paths[1:] {
		for !strings.HasPrefix(p, pre) {
			pre = pre[:len(pre)-1]
		}
	}
	if i := strings.LastIndex(pre, "/"); i >= 0 {
		return pre[:i+1]
	}
	return ""
}

type tileFlag struct{ glyph, color, tip, text string }

func overlapLabel(list []overlap) string {
	var who []string
	for _, o := range list {
		if !slices.Contains(who, o.With) {
			who = append(who, o.With)
		}
	}
	if len(who) == 1 && who[0] != "" {
		return clip(who[0], 18)
	}
	return plural(len(who), "session")
}

func bareFlags(fs []tileFlag) []tileFlag {
	out := slices.Clone(fs)
	for i := range out {
		if out[i].glyph != "" {
			out[i].text = ""
		}
	}
	return out
}

func flagW(f tileFlag) float64 {
	switch {
	case f.text == "":
		return math.Ceil(iconW(f.glyph, 13))
	case f.glyph == "":
		return math.Ceil(textW(f.text, 11, false)) + 12
	}
	return math.Ceil(iconW(f.glyph, 11)) + 4 + math.Ceil(drawnW(f.text, 11, caution.TextOpts{Weight: 550})) + 16
}

func flagsW(fs []tileFlag) float64 {
	w := 0.0
	for i, f := range fs {
		if i > 0 {
			w += 6
		}
		w += flagW(f)
	}
	return w
}

func (h *Hub) sessionFlags(a *Agent, s Status, brief bool) []tileFlag {
	var out []tileFlag
	if tip := h.overlapNote(a); tip != "" {
		out = append(out, tileFlag{icOverlap, "$stNeed", tip, overlapLabel(h.overlaps(a))})
	}
	if len(s.Conflicts) > 0 {
		out = append(out, tileFlag{icAlert, "$stFail", conflictTip(cmp.Or(s.ConflictsInto, filepath.Base(s.Meta.Repo)), s.Conflicts), ""})
	}
	if capped, why := h.goalCappedShown(s.Meta.Goal); capped {
		out = append(out, tileFlag{icZap, "$stNeed", "Goal cap reached: " + why + ". The dispatcher cannot start or message sessions in it; your own messages still go through.", ""})
	}
	if brief && s.Meta.Brief != "" {
		out = append(out, tileFlag{icBot, "$inkFaint", s.Meta.Brief, ""})
	}
	return append(out, h.scripts.badgesFor(a)...)
}

type flagRow struct {
	box *caution.StackNode
	key string
	w   float64
}

func newFlagRow() *flagRow { return &flagRow{box: caution.HStack().Gap(6).Align("center")} }

func (r *flagRow) set(fs []tileFlag) {
	var key strings.Builder
	for _, f := range fs {
		key.WriteString(f.glyph + f.color + f.tip + f.text + "\x00")
	}
	if key.String() == r.key {
		return
	}
	r.key = key.String()
	r.box.Clear()
	r.w = flagsW(fs)
	for _, f := range fs {
		w := flagW(f)
		switch {
		case f.text == "":
			r.box.Add(icon(f.glyph, 13, f.color).Tip(f.tip).Width(w))
		case f.glyph == "":
			r.box.Add(caution.Panel().Width(w).Height(18).Radius(9).Border(f.color, 1).Tip(f.tip).Kids(
				caution.Label(f.text).FontSize(11).Color(f.color).Anchor(caution.A{CenterX: px(0), CenterY: px(0)})))
		default:
			r.box.Add(caution.Panel().Width(w).Height(18).Radius(9).Border(f.color, 1).Tip(f.tip).Kids(
				caution.HStack().Gap(4).Align("center").Anchor(caution.A{Left: px(8), CenterY: px(0)}).Kids(
					icon(f.glyph, 11, f.color),
					caution.Label(f.text).FontSize(11).Weight(550).Color(f.color))))
		}
	}
}
