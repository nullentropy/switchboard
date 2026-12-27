package main

import (
	"cmp"
	"fmt"
	"path"
	"slices"
	"strings"
	"time"

	caution "github.com/nullentropy/caution"

	"switchboard/repo"
)

const (
	reviewListDefault = 300.0
	reviewListMin     = 200.0
	reviewPaneDefault = 380.0
	reviewPaneMin     = 260.0
	reviewDiffMin     = 320.0
	reviewHintH       = 30.0
	splitGap          = 6.0
)

type reviewKey struct {
	a    *Agent
	path string
}

type reviewView struct {
	v                  *View
	ref                ReviewRef
	listW, paneW       float64
	d                  reviewData
	have               bool
	want               *Agent
	aim                *reviewAim
	node               *caution.PanelNode
	title, sum         *caution.LabelNode
	ends               *caution.StackNode
	list               *caution.StackNode
	rows               map[reviewKey]*caution.PanelNode
	keys               []reviewKey
	fileHead, diffArea *caution.PanelNode
	msg                *caution.LabelNode
	dv                 *diffView
	selBar             *caution.PanelNode
	sel                reviewKey
	lines              []repo.DiffLine
	whole              map[reviewKey]bool
	sources            map[string][]string
	blob               blobSlot
	pane               *reviewPane
	kept               keptRows
	headSig, endsSig   string
	overSig            string
	over               *caution.ScrollNode
	heads              []postHead
	headWord           *caution.LabelNode
	headStat           statView
}

type reviewRow struct {
	a    *Agent
	kind string
}

type reviewAim struct {
	a     *Agent
	path  string
	lines []repo.DiffLine
	sel   bool
}

func (v *View) reviewLines(a *Agent, path string, lines []repo.DiffLine, sel bool) {
	if ref, ok := v.hub.reviewFor(a); ok {
		v.openReviewAt(ref, a, &reviewAim{a: a, path: path, lines: lines, sel: sel})
	}
}

func (v *View) openReview(ref ReviewRef, at *Agent) { v.openReviewAt(ref, at, nil) }

func (v *View) openReviewAt(ref ReviewRef, at *Agent, aim *reviewAim) {
	ref.Told = ""
	if rv := v.review; rv != nil {
		if rv.ref.same(ref) {
			rv.aim = aim
			if !rv.aimAt() {
				rv.pickGroup(at)
			}
			return
		}
		v.closeReview()
	}
	v.closeDialog()
	rv := &reviewView{v: v, ref: ref, want: at, aim: aim, whole: map[reviewKey]bool{}, sources: map[string][]string{}}
	if ref.PR != nil {
		rv.want, rv.aim = nil, nil
	}
	rv.build()
	v.review = rv
	v.setCompact(true)
	v.body.Add(rv.node)
	rv.d, rv.have = v.hub.reviewOf(ref)
	rv.render()
	rv.pane.update()
	v.hub.refreshReview(ref, false)
}

func (v *View) closeReview() {
	rv := v.review
	if rv == nil {
		return
	}
	v.closeDialog()
	rv.node.Remove()
	v.review = nil
	if v.focus == nil {
		v.setCompact(false)
	}
}

func (v *View) openReviewOf(a *Agent) {
	if ref, ok := v.hub.reviewFor(a); ok {
		v.openReview(ref, a)
	}
}

func (v *View) reviewTarget() { v.openReviewOf(v.target()) }

func (v *View) reviewReady(r ReviewRef) {
	rv := v.review
	if rv == nil || !rv.ref.same(r) {
		return
	}
	if d, ok := v.hub.reviewOf(r); ok {
		rv.d, rv.have = d, true
		rv.render()
	}
}

func (v *View) commentsChanged(a *Agent) {
	if rv := v.review; rv != nil {
		if _, ok := rv.d.group(a); ok {
			rv.render()
		}
	}
}

func (v *View) reviewSessionChanged(a *Agent) {
	rv := v.review
	if rv == nil {
		return
	}
	if r, ok := v.hub.reviewFor(a); ok && r.same(rv.ref) && (rv.ref.PR != nil || a.meta().Review == nil) {
		v.hub.refreshReview(rv.ref, false)
	}
}

func (rv *reviewView) build() {
	v := rv.v
	rv.title = caution.Label("").FontSize(15).Weight(650)
	rv.sum = caution.Label("").FontSize(12).Color("$inkFaint")
	rv.ends = caution.HStack().Gap(8).Align("center").Anchor(caution.A{Right: px(14), CenterY: px(0)})
	top := caution.Panel().Dock("top").Height(changesTopH).Bg("$titlebar").Kids(
		caution.HStack().Gap(8).Align("center").Anchor(caution.A{Left: px(14), CenterY: px(0)}).Kids(
			iconButton(icBack, "Leave the review (Esc)", v.closeReview)),
		caution.VStack().Gap(3).Clips().Anchor(caution.A{Left: px(58), Right: px(440), CenterY: px(0)}).Kids(rv.title, rv.sum),
		rv.ends,
	)
	rv.list = caution.VStack().Gap(1).Pad(6).Align("stretch").Anchor(caution.A{Left: px(0), Right: px(0), Top: px(0)})
	rv.fileHead = caution.Panel().Dock("top").Height(changesFileH).Bg("$panel")
	rv.dv = newDiffView()
	rv.dv.measure = rv.diffSize
	rv.dv.onLink = v.openLink
	rv.dv.onTick = rv.dv.reveal
	rv.dv.actions = rv.hunkActions
	rv.dv.onSelect = rv.selected
	rv.selBar = caution.Panel().Height(48).Width(0).Radius(8).Bg("$panel").Border("$edgeSoft", 1).
		Anchor(caution.A{Right: px(18), Bottom: px(16)})
	rv.msg = caution.Label("").FontSize(13).Color("$inkDim").Wrap().
		Anchor(caution.A{Left: px(28), Right: px(28), Top: px(28)})
	rv.diffArea = caution.Panel().Bg("$codeBg")
	rv.pane = newReviewPane(rv)
	foot := caution.Panel().Dock("bottom").Height(reviewHintH).Bg("$panelAlt").Clips().Kids(
		hints([][2]string{{"J K", "next change"}, {"↑ ↓", "next file"}, {"N", "next comment"}, {"C", "comment"}, {"S", "side by side"}, {"W", "whole file"}, {"Esc", "leave"}}).
			Anchor(caution.A{Left: px(18), CenterY: px(0)}))
	rule := func(dock caution.DockSide) *caution.PanelNode {
		return caution.Panel().Dock(dock).Height(1).Bg("$edgeSoft")
	}
	edge := func(a caution.A) *caution.PanelNode {
		a.Top, a.Bottom = px(0), px(0)
		return caution.Panel().Width(1).Bg("$edgeSoft").Anchor(a)
	}
	rv.listW = savedWidth(v.set.ReviewListW, reviewListDefault, reviewListMin)
	rv.paneW = savedWidth(v.set.ReviewPaneW, reviewPaneDefault, reviewPaneMin)
	inner := caution.HSplit().Anchor(fill()).PinEnd().Pos(rv.paneW).Min(reviewDiffMin, reviewPaneMin)
	inner.OnResize(func(pos float64) { rv.resized(rv.listW, pos) })
	outer := caution.HSplit().Anchor(fill()).Pos(rv.listW).Min(reviewListMin, reviewDiffMin+splitGap+reviewPaneMin)
	outer.OnResize(func(pos float64) { rv.resized(pos, rv.paneW) })
	rv.node = caution.Panel().Bg("$bg").Anchor(fill()).Kids(
		caution.Glass().Anchor(fill()).OnPick(func(_, _ float64, _ caution.Node) {}),
		caution.Dock().Anchor(fill()).Kids(
			top,
			rule("top"),
			foot,
			rule("bottom"),
			caution.Panel().Bg("$panelAlt").Kids(outer.Kids(
				caution.Panel().Bg("$panelAlt").Kids(caution.Scroll().NoFade().Anchor(fill()).Kids(rv.list)),
				caution.Panel().Bg("$bg").Kids(
					inner.Kids(
						caution.Panel().Kids(
							caution.Dock().Anchor(fill()).Kids(rv.fileHead, rule("top"), rv.diffArea),
							edge(caution.A{Right: px(0)})),
						rv.pane.node,
					),
					edge(caution.A{Left: px(0)}),
				),
			)),
		),
	)
}

func savedWidth(saved int, def, least float64) float64 {
	if saved <= 0 {
		return def
	}
	return max(float64(saved), least)
}

func splitFirst(main, at, minA, minB float64) float64 {
	return min(max(at, minA), max(minA, main-splitGap-minB))
}

func (rv *reviewView) widths() (list, diff, pane float64) {
	w, _ := rv.v.s.Viewport()
	list = splitFirst(w, rv.listW, reviewListMin, reviewDiffMin+splitGap+reviewPaneMin)
	rest := w - list - splitGap
	diff = splitFirst(rest, rest-splitGap-rv.paneW, reviewDiffMin, reviewPaneMin)
	return list, diff, rest - splitGap - diff
}

func (rv *reviewView) resized(list, pane float64) {
	rv.listW, rv.paneW = list, pane
	go rv.v.hub.UpdateSettings(func(s *Settings) { s.ReviewListW, s.ReviewPaneW = int(list), int(pane) })
	rv.render()
	rv.dv.bind()
}

func (rv *reviewView) diffSize() (float64, float64) {
	v := rv.v
	_, h := v.s.Viewport()
	head, _ := v.header.Prop("height").(float64)
	bar, _ := v.uiBar.Prop("height").(float64)
	_, diff, _ := rv.widths()
	return diff, h - head - bar - 1 - changesTopH - 1 - changesFileH - 1 - reviewHintH - 1
}

func (rv *reviewView) pull() *PullRequest {
	if rv.ref.PR == nil || len(rv.d.groups) == 0 || rv.d.groups[0].a == nil {
		return rv.ref.PR
	}
	if r := rv.d.groups[0].a.meta().Review; r != nil && r.PR != nil {
		return r.PR
	}
	return rv.ref.PR
}

func (rv *reviewView) drawHead() {
	h := rv.v.hub
	title := "Review · " + h.reviewTitle(rv.ref)
	if pr := rv.pull(); pr != nil && pr.Title != "" {
		title += "  " + pr.Title
	}
	rv.title.SetText(clip(title, 90))
	rv.sum.SetText(rv.summary())
	n := h.reviewComments(rv.ref)
	sig := fmt.Sprintf("%t\x00%t\x00%d", rv.v.reviewSplit, rv.ref.PR != nil, n)
	if sig == rv.endsSig {
		return
	}
	rv.endsSig = sig
	rv.ends.Clear()
	rv.ends.Add(rv.layoutToggle())
	if rv.ref.PR != nil {
		label := "Post review…"
		rv.ends.Add(caution.Button(label).Primary().Width(labelW(label, 13, 600) + 32).
			Tip("Post your comments to GitHub as one review").OnClick(rv.openPost))
	} else if n > 0 {
		label := "Send " + plural(n, "comment")
		rv.ends.Add(caution.Button(label).Primary().Width(labelW(label, 13, 600) + 32).
			Tip("Send each session its comments as one message").OnClick(rv.send))
	}
	rv.ends.Add(iconButton(icRetry, "Check again", func() { h.refreshReview(rv.ref, true) }))
}

func (rv *reviewView) summary() string {
	if !rv.have {
		return "Reading the changes…"
	}
	files, added, deleted := 0, 0, 0
	for _, g := range rv.d.groups {
		files += len(g.c.files)
		added += g.c.added
		deleted += g.c.deleted
	}
	var parts []string
	if pr := rv.pull(); pr != nil {
		if pr.Author != "" {
			parts = append(parts, "by "+pr.Author)
		}
		if pr.Base != "" {
			parts = append(parts, pr.Head+" into "+pr.Base)
		}
	} else if n := len(rv.d.groups); n > 1 {
		parts = append(parts, plural(n, "session"))
	}
	parts = append(parts, plural(files, "file"), diffStat(added, deleted))
	if n := rv.v.hub.reviewComments(rv.ref); n > 0 {
		parts = append(parts, plural(n, "comment"))
	}
	return strings.Join(parts, " · ")
}

func (rv *reviewView) layoutToggle() *caution.PanelNode {
	split := rv.v.reviewSplit
	seg := func(label string, on bool, pick func()) *caution.PanelNode {
		bg, ink := "", "$inkFaint"
		if on {
			bg, ink = "$control", "$ink"
		}
		return caution.Panel().Width(labelW(label, 12, 550)+20).Height(22).Radius(5).Bg(bg).Kids(
			caution.Label(label).FontSize(12).Weight(550).Color(ink).Anchor(caution.A{CenterX: px(0), CenterY: px(0)}),
			caution.Glass().HoverFill("$hover").Anchor(fill()).Tip("Switch the layout (S)").
				OnPick(func(_, _ float64, _ caution.Node) { pick() }))
	}
	a := seg("Unified", !split, func() { rv.setSplit(false) })
	b := seg("Side by side", split, func() { rv.setSplit(true) })
	return caution.Panel().Width(propW(a)+propW(b)+8).Height(28).Radius(7).Bg("$panelAlt").Border("$edgeSoft", 1).Kids(
		caution.HStack().Gap(2).Align("center").Anchor(caution.A{Left: px(2), CenterY: px(0)}).Kids(a, b))
}

func (rv *reviewView) setSplit(on bool) {
	if rv.v.reviewSplit == on {
		return
	}
	rv.v.reviewSplit = on
	rv.dv.setSplit(on)
	rv.drawHead()
}

func faintRow(text string) *caution.PanelNode {
	return caution.Panel().Height(26).Kids(
		caution.Label(text).FontSize(12).Color("$inkFaint").Clips().Anchor(caution.A{Left: px(26), Right: px(8), CenterY: px(0)}))
}

func (rv *reviewView) render() {
	rv.drawHead()
	rv.rows, rv.keys = map[reviewKey]*caution.PanelNode{}, nil
	rv.kept.next()
	switch {
	case !rv.have:
		rv.list.SetKids()
		rv.noFile("")
		return
	case len(rv.d.groups) == 0:
		rv.list.SetKids()
		rv.noFile(cmp.Or(rv.d.err, "There is nothing to review here."))
		return
	}
	var kids []caution.Node
	faint := func(a *Agent, kind, text string) {
		kids = append(kids, reuse(&rv.kept, reviewRow{a, kind}, text, func() *caution.PanelNode { return faintRow(text) }))
	}
	if rv.ref.PR != nil && rv.d.groups[0].a != nil {
		k := reviewKey{rv.d.groups[0].a, ""}
		row := reuse(&rv.kept, k, "", func() *caution.PanelNode { return rv.overviewRow(k) })
		rv.rows[k] = row
		kids = append(kids, row)
		rv.keys = append(rv.keys, k)
	}
	for _, g := range rv.d.groups {
		if !g.pr {
			it := reuse(&rv.kept, reviewRow{g.a, "group"}, rv.groupSig(g), func() *groupItem { return rv.groupRow(g) })
			it.show(rv.v.set, g)
			kids = append(kids, it.node.Context(rv.v.sessionMenu(g.a)...))
		}
		switch {
		case !g.have:
			faint(g.a, "state", "Reading the folder…")
		case g.c.noGit:
			faint(g.a, "state", "Not a git repository")
		case g.c.err != "":
			faint(g.a, "state", g.c.err)
		case len(g.c.files) == 0:
			faint(g.a, "state", "No changes")
		}
		for i, fd := range g.c.files {
			if i == changesListMax {
				faint(g.a, "more", fmt.Sprintf("%d more files", len(g.c.files)-changesListMax))
				break
			}
			k := reviewKey{g.a, fd.Path}
			n := commentsOn(g.a, fd.Path)
			it := reuse(&rv.kept, k, fmt.Sprintf("%t\x00%d", g.pr, n), func() *fileItem { return rv.fileRow(g, fd, n) })
			it.show(fd)
			rv.rows[k] = it.node
			kids = append(kids, it.node)
			rv.keys = append(rv.keys, k)
		}
	}
	rv.list.SetKids(kids...)
	sel := rv.sel
	if !slices.Contains(rv.keys, sel) {
		sel = reviewKey{}
		if len(rv.keys) > 0 {
			sel = rv.keys[0]
		}
	}
	if rv.want != nil {
		if i := slices.IndexFunc(rv.keys, func(k reviewKey) bool { return k.a == rv.want && k.path != "" }); i >= 0 {
			sel, rv.want = rv.keys[i], nil
		} else if g, ok := rv.d.group(rv.want); !ok || g.have {
			rv.want = nil
		}
	}
	if rv.aimAt() {
		return
	}
	if sel == (reviewKey{}) {
		rv.noFile("No changes to review.")
		return
	}
	rv.pick(sel)
}

func (rv *reviewView) aimAt() bool {
	m := rv.aim
	if m == nil || !rv.have {
		return false
	}
	i := slices.IndexFunc(rv.keys, func(k reviewKey) bool { return k.a == m.a && k.path != "" && samePath(m.path, k.path) })
	if i < 0 {
		if g, ok := rv.d.group(m.a); !ok || g.have {
			rv.aim = nil
		}
		return false
	}
	rv.aim, rv.want = nil, nil
	k := rv.keys[i]
	rv.pick(k)
	if row := rv.rows[k]; row != nil {
		row.Reveal()
	}
	lo, hi, ok := findLines(rv.lines, m.lines)
	switch {
	case !ok:
	case m.sel:
		rv.dv.selectSrc(lo, hi)
		rv.selected(rv.dv.selection())
	default:
		for _, r := range changeRuns(rv.lines) {
			if r[1] >= lo && r[0] <= hi {
				rv.dv.setCursor(r[0], r[1])
				break
			}
		}
	}
	return true
}

func findLines(lines, want []repo.DiffLine) (int, int, bool) {
	changed := func(l repo.DiffLine) bool { return l.Kind == '+' || l.Kind == '-' }
	lineNo := func(l repo.DiffLine) int { return cmp.Or(l.New, l.Old) }
	for _, keep := range []func(repo.DiffLine) bool{isCode, changed} {
		var core []repo.DiffLine
		for _, l := range want {
			if keep(l) {
				core = append(core, l)
			}
		}
		var idx []int
		for i, l := range lines {
			if keep(l) {
				idx = append(idx, i)
			}
		}
		best, gap := -1, 0
		for s := 0; len(core) > 0 && s+len(core) <= len(idx); s++ {
			if !slices.EqualFunc(core, idx[s:s+len(core)], func(w repo.DiffLine, i int) bool {
				return w.Kind == lines[i].Kind && squash(w.Text) == squash(lines[i].Text)
			}) {
				continue
			}
			if g := dist(lineNo(lines[idx[s]]), lineNo(core[0])); best < 0 || g < gap {
				best, gap = s, g
			}
		}
		if best >= 0 {
			return idx[best], idx[best+len(core)-1], true
		}
	}
	return 0, 0, false
}

func (rv *reviewView) noFile(text string) {
	rv.fileHead.Clear()
	rv.fileHead.Height(0)
	rv.headSig = ""
	rv.message(text)
}

func (rv *reviewView) pickGroup(a *Agent) {
	if a == nil {
		return
	}
	if i := slices.IndexFunc(rv.keys, func(k reviewKey) bool { return k.a == a && k.path != "" }); i >= 0 {
		rv.goTo(rv.keys[i])
		return
	}
	rv.want = a
}

func (rv *reviewView) goTo(k reviewKey) {
	if k != rv.sel {
		rv.pick(k)
	}
	if row := rv.rows[k]; row != nil {
		row.Reveal()
	}
}

func (rv *reviewView) groupSig(g reviewGroup) string {
	m := g.a.meta()
	listW, _, _ := rv.widths()
	return fmt.Sprintf("%s\x00%t\x00%s\x00%t\x00%s\x00%g", m.Title, g.worktree, g.base, canStage(m), finishLabels[g.cli], listW)
}

type groupItem struct {
	node  *caution.PanelNode
	names *caution.StackNode
	glyph *caution.LabelNode
	stat  *caution.RichTextNode
	shown string
}

func (rv *reviewView) groupRow(g reviewGroup) *groupItem {
	m := g.a.meta()
	listW, _, _ := rv.widths()
	what := "Since the session started"
	if g.worktree {
		what = "Branch against " + cmp.Or(g.base, "its base")
	}
	act, actW := caution.Panel().Width(0).Height(18), 0.0
	switch {
	case canStage(m):
		act, actW = linkChip("Stage", "Stage this session's changes. Other sessions' changes in the same files stay unstaged.", func() { rv.v.stageSession(g.a) }), linkW("Stage")
	case finishLabels[g.cli] != "":
		label := finishLabels[g.cli] + "…"
		act, actW = linkChip(label, "Merge this session's branch, or open a "+strings.ToLower(finishTitle(g.cli)), func() { rv.v.openPRDialog(g.a, g.cli) }), linkW(label)
	}
	it := &groupItem{glyph: icon("", 12, "$inkDim"), stat: caution.RichText().FontSize(11).Anchor(caution.A{Right: px(8), Top: px(10)})}
	it.names = caution.HStack().Gap(7).Align("center").Clips().Kids(
		it.glyph,
		caution.Label(m.Title).FontSize(13).Weight(650),
	)
	it.node = caution.Panel().Height(48).Kids(
		it.names,
		it.stat,
		caution.Label(fitText(what, 11, listW-12-27-actW-16)).FontSize(11).Color("$inkFaint").Tip(what).Anchor(caution.A{Left: px(27), Top: px(28)}),
		act.Anchor(caution.A{Right: px(4), Top: px(26)}),
	)
	return it
}

func (it *groupItem) show(set Settings, g reviewGroup) {
	glyph, ink := sessionGlyph(set, g.a.meta(), "$inkDim")
	it.glyph.SetText(glyph).Color(ink)
	sig := fmt.Sprint(g.c.added, g.c.deleted)
	if sig == it.shown {
		return
	}
	it.shown = sig
	statW := 0.0
	var spans []caution.Span
	if g.c.added+g.c.deleted > 0 {
		spans = statSpans(g.c.added, g.c.deleted)
		statW = textW(diffStat(g.c.added, g.c.deleted), 11, true) + 4
	}
	it.stat.SetSpans(spans...).Width(statW)
	it.names.Anchor(caution.A{Left: px(8), Right: px(statW + 16), Top: px(8)})
}

func linkW(label string) float64 { return textW(label, 11, false) + 14 }

func fitText(s string, size, w float64) string {
	if textW(s, size, false) <= w {
		return s
	}
	r := []rune(s)
	for len(r) > 1 && textW(string(r)+"…", size, false) > w {
		r = r[:len(r)-1]
	}
	return string(r) + "…"
}

func linkChip(label, tip string, fn func()) *caution.PanelNode {
	return caution.Panel().Width(linkW(label)).Height(18).Radius(4).Kids(
		caution.Label(label).FontSize(11).Weight(600).Color("$accent").Anchor(caution.A{CenterX: px(0), CenterY: px(0)}),
		caution.Glass().HoverFill("$hover").Anchor(fill()).Tip(tip).OnPick(func(_, _ float64, _ caution.Node) { fn() }))
}

func countBadge(n int, tip string, fn func()) *caution.PanelNode {
	if n == 0 {
		return caution.Panel().Width(0)
	}
	return caution.Panel().Width(noteBadgeW(n)).Height(18).Radius(9).Bg("$accent").Kids(
		caution.HStack().Gap(4).Align("center").Anchor(caution.A{CenterX: px(0), CenterY: px(0)}).Kids(
			icon(icNote, 11, "$bg"),
			caution.Label(fmt.Sprint(n)).FontSize(11).Weight(700).Color("$bg")),
		caution.Glass().HoverFill("$hover").Anchor(fill()).Tip(tip).OnPick(func(_, _ float64, _ caution.Node) { fn() }))
}

func commentsOn(a *Agent, path string) int {
	n := 0
	for _, c := range a.meta().Comments {
		if c.Path == path {
			n++
		}
	}
	return n
}

func (rv *reviewView) fileRow(g reviewGroup, fd repo.FileDiff, n int) *fileItem {
	k := reviewKey{g.a, fd.Path}
	indent := 8.0
	if !g.pr {
		indent = 18
	}
	right := 8.0
	if n > 0 {
		right += noteBadgeW(n) + 6
	}
	return newFileItem(fd, indent, right, func() { rv.pick(k) },
		countBadge(n, plural(n, "comment")+" on this file", func() { rv.pick(k); rv.nextCard(1) }).Anchor(caution.A{Right: px(8), CenterY: px(0)}))
}

func (rv *reviewView) overviewRow(k reviewKey) *caution.PanelNode {
	row := caution.Panel().Height(30).Radius(6).Kids(
		icon(icNote, 12, "$inkDim").Anchor(caution.A{Left: px(9), CenterY: px(0)}),
		caution.Label("Description and conversation").FontSize(12).Weight(600).Anchor(caution.A{Left: px(28), CenterY: px(0)}),
		caution.Glass().HoverFill("$hover").Anchor(fill()).OnPick(func(_, _ float64, _ caution.Node) { rv.pick(k) }),
	)
	return row
}

func (rv *reviewView) lookup(k reviewKey) (reviewGroup, repo.FileDiff, bool) {
	g, ok := rv.d.group(k.a)
	if !ok {
		return g, repo.FileDiff{}, false
	}
	fd, ok := g.file(k.path)
	return g, fd, ok
}

func (rv *reviewView) sourceKey(g reviewGroup, fd repo.FileDiff) string {
	return g.c.on + "\x00" + g.c.top + "\x00" + g.c.tree + "\x00" + fd.Path
}

func spotsKey(spots []noteSpot) string {
	var b strings.Builder
	for _, s := range spots {
		fmt.Fprintf(&b, "%s|%d|%d|%s|%s\x00", s.id, s.from, s.after, s.who, s.text)
	}
	return b.String()
}

func (rv *reviewView) pick(k reviewKey) {
	if old := rv.rows[rv.sel]; old != nil && rv.sel != k {
		old.Bg("")
	}
	same := rv.sel == k
	rv.sel = k
	if row := rv.rows[k]; row != nil {
		row.Bg("$control")
	}
	if k.path == "" {
		rv.showOverview()
		return
	}
	g, fd, ok := rv.lookup(k)
	if !ok {
		return
	}
	rv.drawFileHead(k, g, fd)
	rv.lines = nil
	switch {
	case fd.Binary:
		rv.showBlob(k, g, fd)
	case fd.TooLarge:
		rv.message("This diff is too large to show here. Open the file in your editor.")
	case len(fd.Lines) == 0 && fd.Status == 'R':
		rv.message("Renamed without changes.")
	case len(fd.Lines) == 0:
		rv.message("No line changes. Only the file's mode changed, or it is empty.")
	default:
		lines, foot := fd.Lines, ""
		if fd.More > 0 {
			foot = fmt.Sprintf("%d more lines not shown. Open the file in your editor to see the rest.", fd.More)
		}
		if rv.whole[k] {
			if src, ok := rv.sources[rv.sourceKey(g, fd)]; ok {
				lines = wholeFile(fd.Lines, src)
			} else {
				rv.loadSource(k, g, fd)
			}
		}
		spots := rv.spots(g, fd, lines)
		shown := rv.dv.node.Parent() != nil
		rv.lines = lines
		rv.diffArea.SetKids(rv.dv.node.Anchor(fill()), rv.selBar)
		rv.dv.onDismiss = g.a.DismissNote
		if same && shown {
			rv.dv.update(lines, foot, spots)
			return
		}
		rv.selected(nil)
		rv.dv.split = rv.v.reviewSplit
		rv.dv.setLines(lines, foot)
		rv.dv.setNotes(spots)
	}
}

func (rv *reviewView) drawFileHead(k reviewKey, g reviewGroup, fd repo.FileDiff) {
	word, tok := statusInfo(fd.Status)
	title := fd.Path
	if fd.Status == 'R' && fd.OldPath != "" {
		title = fd.OldPath + " → " + fd.Path
	}
	who := ""
	if rv.ref.PR == nil && len(rv.d.groups) > 1 {
		who = clip(g.title, 32)
	}
	if sig := fmt.Sprintf("%s\x00%s\x00%t\x00%t", title, who, canWhole(fd), rv.whole[k]); sig != rv.headSig || rv.fileHead.NumKids() == 0 {
		rv.headSig = sig
		rv.headWord = caution.Label("").FontSize(11).Weight(650)
		rv.headStat = statView{node: caution.RichText().FontSize(11)}
		row := caution.HStack().Gap(10).Align("center").Anchor(caution.A{Left: px(14), Right: px(14), CenterY: px(0)}).Kids(
			rv.headWord,
			caution.Label(title).FontSize(12).Mono().Clips().Grow(1),
		)
		if who != "" {
			row.Add(caution.Label(who).FontSize(11).Color("$inkFaint"))
		}
		row.Add(rv.headStat.node)
		if canWhole(fd) {
			row.Add(rv.wholeChip(k))
		}
		rv.fileHead.Clear()
		rv.fileHead.Height(changesFileH).Kids(row)
	}
	rv.headWord.SetText(word).Color(tok)
	rv.headStat.show(fd)
}

func (rv *reviewView) wholeChip(k reviewKey) *caution.PanelNode {
	on := rv.whole[k]
	bg, ink := "$panelAlt", "$inkDim"
	if on {
		bg, ink = "$control", "$ink"
	}
	label := "Whole file"
	return caution.Panel().Width(labelW(label, 11, 550)+18).Height(22).Radius(5).Bg(bg).Border("$edgeSoft", 1).Kids(
		caution.Label(label).FontSize(11).Weight(550).Color(ink).Anchor(caution.A{CenterX: px(0), CenterY: px(0)}),
		caution.Glass().HoverFill("$hover").Anchor(fill()).Tip("Show the whole file, or only the changed parts (W)").
			OnPick(func(_, _ float64, _ caution.Node) { rv.toggleWhole() }))
}

func (rv *reviewView) toggleWhole() {
	k := rv.sel
	_, fd, ok := rv.lookup(k)
	if !ok || !canWhole(fd) {
		return
	}
	rv.whole[k] = !rv.whole[k]
	rv.dv.cursor = [2]int{-1, -1}
	rv.pick(k)
}

func (rv *reviewView) loadSource(k reviewKey, g reviewGroup, fd repo.FileDiff) {
	key := rv.sourceKey(g, fd)
	go func() {
		src, err := g.c.source(fd, "new")
		rv.v.s.Update(func() {
			if err != nil {
				rv.whole[k] = false
				rv.v.toast("Couldn't read the whole file: " + err.Error())
			} else {
				rv.sources[key] = src
			}
			if rv.v.review == rv && rv.sel == k {
				rv.pick(k)
			}
		})
	}()
}

func (rv *reviewView) spots(g reviewGroup, fd repo.FileDiff, lines []repo.DiffLine) []noteSpot {
	var out []noteSpot
	m := g.a.meta()
	if !g.pr && !m.NotesHidden {
		out = append(out, changeSpots(repo.FileDiff{Path: fd.Path, Lines: lines}, g.c.notes)...)
	}
	for _, c := range m.Comments {
		if c.Path != fd.Path {
			continue
		}
		from, after, ok := commentSpot(lines, c)
		if !ok {
			continue
		}
		sp := noteSpot{id: "c:" + c.ID, text: c.Text, side: c.Side, from: from, after: after, kind: "comment", who: "Your comment"}
		sp.acts = []rowAction{{"Edit", func() { rv.editComment(g.a, c) }}, {"Delete", func() { g.a.DropComments(c.ID) }}}
		if c.By == "agent" {
			sp.who = "Drafted by the agent"
			sp.acts = append([]rowAction{{"Keep", func() { g.a.SetComment(c.ID, c.Text) }}}, sp.acts...)
		}
		out = append(out, sp)
	}
	if p := rv.d.pr; p != nil && g.pr {
		for _, t := range p.threads {
			if t.path != fd.Path {
				continue
			}
			sp := noteSpot{id: fmt.Sprintf("t:%d", t.id), side: t.side, from: -1, kind: "thread", who: threadWho(t), text: threadText(t)}
			lo := cmp.Or(t.start, t.line)
			for i, l := range lines {
				if n, ok := onSide(l, t.side); ok && n >= lo && n <= t.line {
					if sp.from < 0 {
						sp.from = i
					}
					sp.after = i
				}
			}
			if sp.from >= 0 {
				out = append(out, sp)
			}
		}
	}
	return out
}

func threadWho(t prThread) string {
	if len(t.posts) == 0 {
		return ""
	}
	if n := len(t.posts) - 1; n > 0 {
		return t.posts[0].who + " · " + plural(n, "reply")
	}
	return t.posts[0].who
}

func threadText(t prThread) string {
	var parts []string
	for i, p := range t.posts {
		text := strings.TrimSpace(p.text)
		if i > 0 {
			text = "**" + p.who + "**: " + text
		}
		parts = append(parts, text)
	}
	return strings.Join(parts, "\n\n")
}

func (rv *reviewView) message(text string) {
	if text == "" {
		rv.diffArea.SetKids()
		return
	}
	rv.diffArea.SetKids(rv.msg.SetText(text))
}

func (rv *reviewView) showOverview() {
	if rv.headSig != "overview" || rv.fileHead.NumKids() == 0 {
		rv.headSig = "overview"
		rv.fileHead.Clear()
		rv.fileHead.Height(changesFileH).Kids(
			caution.Label("Description and conversation").FontSize(12).Weight(650).Anchor(caution.A{Left: px(14), CenterY: px(0)}))
	}
	rv.selected(nil)
	rv.lines = nil
	pr := rv.pull()
	if pr == nil {
		rv.message("")
		return
	}
	sig := fmt.Sprintf("%+v\x00%+v\x00%s", *pr, rv.d.pr, rv.d.err)
	if sig == rv.overSig && rv.over != nil && rv.over.Parent() != nil {
		for _, h := range rv.heads {
			h.node.SetSpans(postSpans(h.post)...)
		}
		return
	}
	rv.overSig, rv.heads = sig, nil
	open := rv.v.openLink
	col := caution.VStack().Gap(14).Pad(28).Align("stretch").Anchor(caution.A{Left: px(0), Right: px(0), Top: px(0)})
	col.Add(caution.RichText(caution.Span{Text: pr.Title, Bold: true}).FontSize(17).Selectable())
	line := []caution.Span{{Text: fmt.Sprintf("%s wants to merge %s into %s", pr.Author, pr.Head, pr.Base), Color: "$inkDim"}}
	if p := rv.d.pr; p != nil && p.state != "" && p.state != "open" {
		line = append(line, caution.Span{Text: " · " + p.state, Color: "$inkDim"})
	}
	col.Add(linkText(line, open).FontSize(12))
	if pr.URL != "" {
		col.Add(linkText([]caution.Span{{Text: "Open on GitHub", Color: "$accent", Action: pr.URL}}, open).FontSize(12))
	}
	p := rv.d.pr
	switch {
	case p == nil && rv.d.err != "":
		col.Add(caution.RichText(caution.Span{Text: rv.d.err}).FontSize(13).Color("$stFail"))
	case p == nil:
		col.Add(caution.Label("Reading the pull request…").FontSize(13).Color("$inkFaint"))
	default:
		if body := strings.TrimSpace(p.body); body != "" {
			col.Add(linkText(markdownSpans(body), open).FontSize(13).Selectable())
		} else {
			col.Add(caution.Label("No description.").FontSize(13).Color("$inkFaint"))
		}
		if len(p.talk) > 0 {
			col.Add(caution.Label("Conversation").FontSize(13).Weight(650).Color("$inkDim"))
			for _, t := range p.talk {
				col.Add(rv.postNode(t, open))
			}
		}
		if len(p.stale) > 0 {
			col.Add(caution.Label("Outdated comments").FontSize(13).Weight(650).Color("$inkDim"))
			for _, t := range p.stale {
				col.Add(caution.Label(t.path).FontSize(12).Mono().Color("$inkDim"))
				for _, post := range t.posts {
					col.Add(rv.postNode(post, open))
				}
			}
		}
	}
	rv.over = caution.Scroll().NoFade().Anchor(fill()).Kids(col)
	rv.diffArea.SetKids(rv.over)
}

type postHead struct {
	node *caution.RichTextNode
	post prPost
}

func postSpans(p prPost) []caution.Span {
	head := []caution.Span{{Text: p.who, Bold: true}}
	if p.verdict != "" {
		head = append(head, caution.Span{Text: "  " + p.verdict, Color: "$inkDim"})
	}
	if !p.at.IsZero() {
		head = append(head, caution.Span{Text: "  " + agoLabel(p.at, time.Now()), Color: "$inkFaint"})
	}
	return head
}

func (rv *reviewView) postNode(p prPost, open func(string)) *caution.StackNode {
	head := caution.RichText(postSpans(p)...).FontSize(12)
	rv.heads = append(rv.heads, postHead{head, p})
	col := caution.VStack().Gap(4).Align("stretch").Kids(head)
	if t := strings.TrimSpace(p.text); t != "" {
		col.Add(linkText(markdownSpans(t), open).FontSize(13).Selectable())
	}
	return col
}

func (rv *reviewView) selection() *reviewSel {
	if rv.sel.path == "" {
		return nil
	}
	lines := rv.dv.selection()
	if len(lines) == 0 {
		return nil
	}
	who := ""
	if rv.ref.PR == nil && len(rv.d.groups) > 1 {
		who = rv.sel.a.meta().Title
	}
	return &reviewSel{who: who, path: rv.sel.path, lines: lines}
}

func (rv *reviewView) selected(lines []repo.DiffLine) {
	rv.selBar.Clear()
	rv.pane.showSelection(rv.selection())
	if len(lines) == 0 {
		rv.selBar.Width(0)
		return
	}
	label := fmt.Sprintf("Comment on %d selected lines", len(lines))
	if len(lines) == 1 {
		label = "Comment on the selected line"
	}
	rv.selBar.Width(textW(label, 13, false) + textW("Clear", 13, false) + 90).Kids(
		caution.HStack().Gap(8).Pad(8).Align("center").Anchor(fill()).Kids(
			caution.Button(label).Primary().OnClick(rv.comment),
			caution.Button("Clear").OnClick(func() { rv.dv.clearSelection(); rv.selected(nil) }),
		))
}

func (rv *reviewView) hunkActions(i int) []rowAction {
	if i < 0 || i >= len(rv.lines) || rv.lines[i].Kind != '@' {
		return nil
	}
	return []rowAction{{"Comment", func() {
		end := i + 1
		for end < len(rv.lines) && rv.lines[end].Kind != '@' {
			end++
		}
		rv.commentOn(rv.lines[i+1 : end])
	}}}
}

func changeRuns(lines []repo.DiffLine) [][2]int {
	var out [][2]int
	for i := 0; i < len(lines); i++ {
		if lines[i].Kind != '+' && lines[i].Kind != '-' {
			continue
		}
		j := i
		for j+1 < len(lines) && (lines[j+1].Kind == '+' || lines[j+1].Kind == '-') {
			j++
		}
		out = append(out, [2]int{i, j})
		i = j
	}
	return out
}

func (rv *reviewView) currentChange() []repo.DiffLine {
	if c := rv.dv.cursor; c[0] >= 0 && c[1] < len(rv.lines) {
		return rv.lines[c[0] : c[1]+1]
	}
	runs := changeRuns(rv.lines)
	if len(runs) == 0 {
		return nil
	}
	first := rv.dv.first()
	for _, r := range runs {
		if rv.dv.rowOfSrc(r[0]) >= first {
			return rv.lines[r[0] : r[1]+1]
		}
	}
	return rv.lines[runs[0][0] : runs[0][1]+1]
}

func (rv *reviewView) comment() {
	if _, fd, ok := rv.lookup(rv.sel); ok && fd.Binary {
		rv.commentOnFile()
		return
	}
	lines := rv.dv.selection()
	if len(lines) == 0 {
		lines = rv.currentChange()
	}
	rv.commentOn(lines)
}

func (rv *reviewView) commentOn(lines []repo.DiffLine) {
	g, fd, ok := rv.lookup(rv.sel)
	if !ok {
		return
	}
	c, ok := selectionComment(lines)
	if !ok {
		return
	}
	c.Path = fd.Path
	rv.commentDialog("Comment on "+path.Base(fd.Path)+", "+commentWhere(c), c.Lines, "", "Save", func(text string) {
		c.Text = text
		g.a.AddComment(c)
		rv.dv.clearSelection()
		rv.selected(nil)
	})
}

func (rv *reviewView) editComment(a *Agent, c Comment) {
	rv.commentDialog("Edit comment", c.Lines, c.Text, "Save", func(text string) { a.SetComment(c.ID, text) })
}

func (rv *reviewView) commentDialog(title string, code []string, text, verb string, save func(string)) {
	v := rv.v
	shown := code
	if len(shown) > 6 {
		shown = append(slices.Clone(code[:5]), "…")
	}
	codeH := 0.0
	preview := caution.VStack().Gap(0).Pad(8).Align("stretch")
	for _, l := range shown {
		preview.Add(caution.Label(sliceCols(expandTabs(l), 0, 64)).FontSize(11).Mono().Color("$inkDim"))
	}
	if len(shown) > 0 {
		codeH = float64(len(shown))*16 + 16
	}
	field := caution.TextArea(text).Placeholder("Write a comment").Rows(4).MaxRows(8).EnterSends()
	submit := func(s string) {
		if s = strings.TrimSpace(s); s == "" {
			return
		}
		v.closeDialog()
		save(s)
	}
	field.OnSubmit(submit)
	fieldTop := 16.0
	d := caution.Dialog(title).CardSize(540, codeH+fieldTop+200)
	if codeH > 0 {
		d.Add(caution.Panel().Height(codeH).Bg("$codeBg").Radius(6).Clips().Anchor(caution.A{Left: px(20), Right: px(20), Top: px(16)}).Kids(
			preview.Anchor(caution.A{Left: px(0), Right: px(0), Top: px(0)})))
		fieldTop += codeH + 12
	}
	d.Add(field.Anchor(caution.A{Left: px(20), Right: px(20), Top: px(fieldTop)}))
	d.Add(caution.HStack().Gap(8).Anchor(caution.A{Right: px(20), Bottom: px(20)}).Kids(
		caution.Button("Cancel").OnClick(v.closeDialog),
		caution.Button(verb).Primary().OnClick(func() { submit(valueOf(field)) }),
	))
	v.showDialog(d)
	field.Focus()
}

func (rv *reviewView) send() {
	v := rv.v
	go func() {
		n, err := v.hub.SendComments(rv.ref)
		v.s.Update(func() {
			switch {
			case err != nil:
				v.toast("Couldn't send the comments: " + err.Error() + ".")
			case n > 0:
				v.toast("Sent " + plural(n, "comment") + ".")
			}
		})
	}()
}

func (rv *reviewView) step(dir int) {
	runs := changeRuns(rv.lines)
	cur := rv.dv.cursor
	next := -1
	for k := range runs {
		if dir < 0 {
			k = len(runs) - 1 - k
		}
		r := runs[k]
		if dir > 0 && (cur[0] < 0 || r[0] > cur[1]) || dir < 0 && cur[0] >= 0 && r[1] < cur[0] {
			next = k
			break
		}
	}
	if next >= 0 {
		rv.dv.setCursor(runs[next][0], runs[next][1])
		return
	}
	i := slices.Index(rv.keys, rv.sel)
	for i += dir; i >= 0 && i < len(rv.keys); i += dir {
		k := rv.keys[i]
		if k.path == "" {
			continue
		}
		rv.pick(k)
		if runs = changeRuns(rv.lines); len(runs) == 0 {
			continue
		}
		r := runs[0]
		if dir < 0 {
			r = runs[len(runs)-1]
		}
		rv.dv.setCursor(r[0], r[1])
		rv.goTo(k)
		return
	}
}

func (rv *reviewView) stepFile(dir int) {
	i := slices.Index(rv.keys, rv.sel)
	if i < 0 || i+dir < 0 || i+dir >= len(rv.keys) {
		return
	}
	rv.goTo(rv.keys[i+dir])
}

type cardRef struct {
	key reviewKey
	id  string
}

func (rv *reviewView) cardOrder() []cardRef {
	var out []cardRef
	for _, k := range rv.keys {
		g, fd, ok := rv.lookup(k)
		if !ok {
			continue
		}
		lines := fd.Lines
		if k == rv.sel {
			lines = rv.lines
		}
		spots := rv.spots(g, fd, lines)
		slices.SortStableFunc(spots, func(a, b noteSpot) int { return cmp.Compare(a.after, b.after) })
		for _, sp := range spots {
			out = append(out, cardRef{k, sp.id})
		}
	}
	return out
}

func (rv *reviewView) nextCard(dir int) {
	order := rv.cardOrder()
	if len(order) == 0 {
		return
	}
	i := slices.Index(order, cardRef{rv.sel, rv.dv.focus})
	if i < 0 {
		here := slices.Index(rv.keys, rv.sel)
		i = slices.IndexFunc(order, func(r cardRef) bool { return slices.Index(rv.keys, r.key) >= here })
		if i < 0 {
			i = len(order)
		}
		if dir > 0 {
			i--
		}
	}
	to := order[((i+dir)%len(order)+len(order))%len(order)]
	rv.goTo(to.key)
	rv.dv.reveal(to.id)
}

func (rv *reviewView) openPost() {
	v := rv.v
	a := v.hub.reviewAgent(rv.ref)
	if a == nil {
		v.updateDialog("Post review", "This review's session was removed.")
		return
	}
	if len(rv.d.groups) == 0 {
		v.updateDialog("Post review", "The pull request is still loading.")
		return
	}
	m := a.meta()
	inline, extra := splitPost(m.Comments, rv.d.groups[0])
	pick := 0
	radio := caution.Radio([]string{"Comment", "Approve", "Request changes"}, 0).OnSelect(func(i int) { pick = i })
	summary := caution.TextArea("").Placeholder("Summary, optional").Rows(3).MaxRows(6)
	var says []string
	switch {
	case len(inline) > 0:
		says = append(says, "Posts "+plural(len(inline), "inline comment")+".")
	case len(extra) == 0:
		says = append(says, "You have no comments to post.")
	}
	if len(extra) > 0 {
		says = append(says, plural(len(extra), "comment")+" outside the pull request's diff go in the summary.")
	}
	pr := rv.pull()
	status := caution.Label(strings.Join(says, " ")).FontSize(13).Color("$inkDim").Wrap()
	post := caution.Button("Post review").Primary().OnClick(func() {
		event, body := reviewEvents[pick], valueOf(summary)
		if event != "APPROVE" && strings.TrimSpace(body) == "" && len(m.Comments) == 0 {
			status.SetText("Write a summary, or pick Approve.").Color("$stFail")
			return
		}
		status.SetText("Posting…").Color("$inkDim")
		go func() {
			_, err := v.hub.PostReview(rv.ref, event, body)
			v.s.Update(func() {
				if err != nil {
					status.SetText("The review was not posted: " + err.Error()).Color("$stFail")
					return
				}
				v.closeDialog()
				v.toast(fmt.Sprintf("Posted your review on %s#%d.", pr.Repo, pr.Number))
			})
		}()
	})
	d := caution.Dialog(fmt.Sprintf("Post a review on %s#%d", pr.Repo, pr.Number)).CardSize(500, 330).Kids(
		caution.VStack().Gap(14).Align("stretch").Anchor(caution.A{Left: px(20), Right: px(20), Top: px(16)}).Kids(
			radio,
			status,
		),
		summary.Anchor(caution.A{Left: px(20), Right: px(20), Top: px(150)}),
		caution.HStack().Gap(8).Anchor(caution.A{Right: px(20), Bottom: px(20)}).Kids(
			caution.Button("Cancel").OnClick(v.closeDialog),
			post,
		),
	)
	v.showDialog(d)
}

func (v *View) reviewChip(a *Agent) *caution.PanelNode {
	ref, ok := v.hub.reviewFor(a)
	if !ok {
		return caution.Panel().Width(0).Height(28)
	}
	tip := "Review this session's change"
	switch {
	case a.meta().Review != nil:
		tip = "Open the review"
	case ref.Goal != "":
		tip = "Review what every session in " + ref.Goal + " changed"
	}
	tip = withKey(tip, "review")
	label := "Review"
	return caution.Panel().Height(28).Width(labelW(label, 12, 550)+37).Clips().Radius(7).Bg("$panelAlt").Border("$edgeSoft", 1).Kids(
		caution.HStack().Gap(6).Align("center").Anchor(caution.A{Left: px(9), CenterY: px(0)}).Kids(
			icon(icSearch, 13, "$inkDim"),
			caution.Label(label).FontSize(12).Weight(550).Color("$inkDim")),
		caution.Glass().HoverFill("$hover").Anchor(fill()).Tip(tip).
			OnPick(func(_, _ float64, _ caution.Node) { v.openReview(ref, a) }))
}
