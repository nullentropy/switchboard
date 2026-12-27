package main

import (
	"fmt"
	"path"
	"reflect"
	"strings"

	caution "github.com/nullentropy/caution"

	"switchboard/repo"
)

const (
	changesListW   = 300.0
	changesTopH    = 56.0
	changesFileH   = 34.0
	changesListMax = 500
)

type changesPane struct {
	f                  *focusView
	chip               *caution.PanelNode
	chipStat           *caution.RichTextNode
	node               *caution.PanelNode
	sum                *caution.LabelNode
	list               *caution.StackNode
	fileHead, diffArea *caution.PanelNode
	msg                *caution.LabelNode
	dv                 *diffView
	c                  changes
	have               bool
	sel, want          string
	rows               map[string]*caution.PanelNode
	notesBtn, selBar   *caution.PanelNode
	titles             *caution.StackNode
	kept               keptRows
	headSig, notesSig  string
	notePos, headWord  *caution.LabelNode
	headStat           statView
	blob               blobSlot
}

type keptRows struct{ was, now map[any]keptRow }

type keptRow struct {
	sig string
	val any
}

func (l *keptRows) next() { l.was, l.now = l.now, map[any]keptRow{} }

func reuse[T any](l *keptRows, key any, sig string, build func() T) T {
	if l.now == nil {
		l.now = map[any]keptRow{}
	}
	if r, ok := l.was[key]; ok && r.sig == sig {
		if v, ok := r.val.(T); ok {
			l.now[key] = r
			return v
		}
	}
	v := build()
	l.now[key] = keptRow{sig, v}
	return v
}

type moreRow struct{}

func statSig(fd repo.FileDiff) string {
	return fmt.Sprintf("%c\x00%d\x00%d\x00%t\x00%t\x00%s", fd.Status, fd.Added, fd.Deleted, fd.Binary, fd.TooLarge, fileFlag(fd))
}

type statView struct {
	node  *caution.RichTextNode
	shown string
}

func (s *statView) show(fd repo.FileDiff) {
	if sig := statSig(fd); sig != s.shown {
		s.shown = sig
		s.node.SetSpans(fileStatSpans(fd)...).Width(fileStatW(fd))
	}
}

type fileItem struct {
	node        *caution.PanelNode
	letter      *caution.LabelNode
	names       *caution.StackNode
	stat        statView
	left, right float64
}

func newFileItem(fd repo.FileDiff, left, right float64, pick func(), badge caution.Node) *fileItem {
	dir, base := path.Split(fd.Path)
	it := &fileItem{left: left, right: right}
	it.letter = caution.Label("").FontSize(11).Weight(700).Mono().Anchor(caution.A{Left: px(left), CenterY: px(0)})
	it.names = caution.HStack().Gap(6).Align("center").Clips().Kids(
		caution.Label(base).FontSize(12).Weight(600),
		caution.Label(dir).FontSize(11).Color("$inkFaint").Clips().Grow(1),
	)
	it.stat.node = caution.RichText().FontSize(11).Anchor(caution.A{Right: px(right), CenterY: px(0)})
	it.node = caution.Panel().Height(30).Radius(6).Tip(fd.Path).Kids(
		it.letter, it.names, it.stat.node,
		caution.Glass().HoverFill("$hover").Anchor(fill()).OnPick(func(_, _ float64, _ caution.Node) { pick() }),
		badge,
	)
	it.show(fd)
	return it
}

func (it *fileItem) show(fd repo.FileDiff) {
	if statSig(fd) == it.stat.shown {
		return
	}
	word, tok := statusInfo(fd.Status)
	it.letter.SetText(word[:1]).Color(tok)
	it.names.Anchor(caution.A{Left: px(it.left + 18), Right: px(it.right + fileStatW(fd) + 6), CenterY: px(0)})
	it.stat.show(fd)
}

func newChangesPane(f *focusView) *changesPane {
	p := &changesPane{f: f}
	p.chipStat = caution.RichText().FontSize(11).Width(0)
	p.chip = caution.Panel().Height(28).Width(0).Clips().Radius(7).Bg("$panelAlt").Border("$edgeSoft", 1)
	if f.a == f.v.hub.Dispatcher {
		return p
	}
	p.chip.Kids(
		caution.HStack().Gap(6).Align("center").Anchor(caution.A{Left: px(9), CenterY: px(0)}).Kids(
			icon(icBranch, 13, "$inkDim"),
			caution.Label(chipLabel).FontSize(12).Weight(550).Color("$inkDim"),
			p.chipStat,
		),
		caution.Glass().HoverFill("$hover").Anchor(fill()).
			Tip(withKey("What this session changed in its folder", "changes")).
			OnPick(func(_, _ float64, _ caution.Node) { p.toggle() }),
	)
	p.c, p.have = f.v.hub.changesOf(f.a)
	f.v.hub.ensureChanges(f.a)
	p.drawChip()
	return p
}

const chipLabel = "Changes"

func (p *changesPane) drawChip() {
	if p.f.a == p.f.v.hub.Dispatcher || !p.have || p.c.err != "" {
		return
	}
	if p.c.noGit || len(p.c.files) == 0 {
		p.chip.Width(0)
		p.f.fitHead()
		return
	}
	var spans []caution.Span
	statW := 0.0
	if p.c.added > 0 || p.c.deleted > 0 {
		spans = append(statSpans(p.c.added, p.c.deleted), noteSpans(len(p.c.notes))...)
		statW = textW(diffStat(p.c.added, p.c.deleted), 11, true) + noteSpansW(len(p.c.notes), 11) + 8
	}
	p.chipStat.SetSpans(spans...).Width(statW)
	p.chip.Width(textW(chipLabel, 12, false) + 40 + statW)
	p.f.fitHead()
}

func statSpans(added, deleted int) []caution.Span {
	return []caution.Span{
		{Text: fmt.Sprintf("+%d", added), Mono: true, Color: "$diffAdd"},
		{Text: fmt.Sprintf(" −%d", deleted), Mono: true, Color: "$diffDel"},
	}
}

func (p *changesPane) isOpen() bool { return p.node != nil && p.node.Parent() != nil }

func (p *changesPane) toggle() {
	if p.f.a == p.f.v.hub.Dispatcher {
		return
	}
	if p.isOpen() {
		p.close()
		return
	}
	p.open()
}

func (p *changesPane) openAt(path string) {
	p.want = path
	if p.isOpen() {
		p.render()
		return
	}
	p.open()
}

func (p *changesPane) close() {
	p.want = ""
	if p.node != nil {
		p.node.Remove()
	}
}

func (p *changesPane) open() {
	f := p.f
	if p.node == nil {
		p.build()
	}
	f.showPane(p, p.node)
	p.c, p.have = f.v.hub.changesOf(f.a)
	p.render()
	f.v.hub.refreshChanges(f.a)
}

func (p *changesPane) build() {
	f := p.f
	p.notesBtn = caution.Panel().Height(28).Width(0)
	p.sum = caution.Label("").FontSize(12).Color("$inkFaint")
	p.titles = caution.VStack().Gap(3).Clips().Anchor(caution.A{Left: px(58), Right: px(160), CenterY: px(0)}).Kids(
		caution.Label("Changes · "+clip(f.a.meta().Title, 40)).FontSize(15).Weight(650),
		p.sum,
	)
	top := caution.Panel().Dock("top").Height(changesTopH).Bg("$titlebar").Kids(
		caution.HStack().Gap(8).Align("center").Anchor(caution.A{Left: px(14), CenterY: px(0)}).Kids(
			iconButton(icBack, "Back to the conversation (Esc)", p.close)),
		p.titles,
		caution.HStack().Gap(8).Align("center").Anchor(caution.A{Right: px(14), CenterY: px(0)}).Kids(
			p.notesBtn,
			p.stageBtn(),
			iconButton(icRetry, "Check again", func() { f.v.hub.refreshChanges(f.a) })),
	)
	p.list = caution.VStack().Gap(1).Pad(6).Align("stretch").Anchor(caution.A{Left: px(0), Right: px(0), Top: px(0)})
	p.fileHead = caution.Panel().Dock("top").Height(changesFileH).Bg("$panel")
	p.dv = newDiffView()
	p.dv.measure = p.diffSize
	p.dv.onDismiss = f.dismissNote
	p.dv.onLink = f.v.openLink
	p.dv.onTick = func(id string) { p.goToNote(noteRef{p.sel, id}) }
	p.dv.actions = p.hunkActions
	p.dv.onSelect = p.selected
	p.selBar = caution.Panel().Height(48).Width(0).Radius(8).Bg("$panel").Border("$edgeSoft", 1).
		Anchor(caution.A{Right: px(18), Bottom: px(16)})
	p.msg = caution.Label("").FontSize(13).Color("$inkDim").Wrap().
		Anchor(caution.A{Left: px(28), Right: px(28), Top: px(28)})
	p.diffArea = caution.Panel().Bg("$codeBg")
	right := caution.Dock().Kids(p.fileHead, caution.Panel().Dock("top").Height(1).Bg("$edgeSoft"), p.diffArea)
	p.node = caution.Panel().Bg("$bg").Anchor(fill()).Kids(
		caution.Dock().Anchor(fill()).Kids(
			top,
			caution.Panel().Dock("top").Height(1).Bg("$edgeSoft"),
			caution.Panel().Dock("left").Width(changesListW).Bg("$panelAlt").Kids(
				caution.Scroll().NoFade().Anchor(fill()).Kids(p.list)),
			caution.Panel().Dock("left").Width(1).Bg("$edgeSoft"),
			right,
		),
	)
}

func (p *changesPane) stageBtn() *caution.PanelNode {
	if !canStage(p.f.a.meta()) {
		return caution.Panel().Width(0).Height(0)
	}
	return iconButton(icPlus, "Stage this session's changes. Other sessions' changes in the same files stay unstaged.", func() { p.f.v.stageSession(p.f.a) })
}

func (p *changesPane) diffSize() (float64, float64) {
	v := p.f.v
	w, h := v.s.Viewport()
	head, _ := v.header.Prop("height").(float64)
	bar, _ := v.uiBar.Prop("height").(float64)
	return w - sidebarWidth(float64(v.set.SidebarW)) - changesListW - 2,
		h - head - bar - 1 - changesTopH - 1 - changesFileH - 1
}

func (p *changesPane) show(c changes) {
	if p.have && sameChanges(p.c, c) {
		return
	}
	p.c, p.have = c, true
	p.drawChip()
	if p.isOpen() {
		p.render()
	}
}

func (p *changesPane) render() {
	c := p.c
	p.drawNotesButton()
	p.rows = map[string]*caution.PanelNode{}
	p.kept.next()
	if !p.have || c.noGit || c.err != "" || len(c.files) == 0 {
		p.list.SetKids()
		p.fileHead.Clear()
		p.fileHead.Height(0)
		p.headSig = ""
	}
	switch {
	case !p.have:
		p.sum.SetText("Reading the folder…")
		p.message("")
		return
	case c.noGit:
		p.sum.SetText("Not a git repository")
		p.message("This folder is not in a git repository, so Switchboard can't track what the session changed here.")
		return
	case c.err != "":
		p.sum.SetText("Couldn't read the changes")
		p.message(c.err)
		return
	case len(c.files) == 0:
		p.sum.SetText("Since the session started")
		p.message("No changes in this folder since the session started.")
		return
	}
	files := "files"
	if len(c.files) == 1 {
		files = "file"
	}
	sum := fmt.Sprintf("Since the session started · %d %s · %s", len(c.files), files, diffStat(c.added, c.deleted))
	if c.stale {
		sum += " · as of before " + c.on + " went offline"
	}
	p.sum.SetText(sum)
	var kids []caution.Node
	for i, fd := range c.files {
		if i == changesListMax {
			more := fmt.Sprintf("%d more files", len(c.files)-changesListMax)
			kids = append(kids, reuse(&p.kept, moreRow{}, more, func() *caution.LabelNode {
				return caution.Label(more).FontSize(12).Color("$inkFaint")
			}))
			break
		}
		notes := notesIn(c.notes, fd.Path)
		it := reuse(&p.kept, fd.Path, fmt.Sprint(notes), func() *fileItem { return p.fileRow(fd, notes) })
		it.show(fd)
		p.rows[fd.Path] = it.node
		kids = append(kids, it.node)
	}
	p.list.SetKids(kids...)
	if i := p.findTail(p.want); i >= 0 {
		p.sel, p.want = c.files[i].Path, ""
	}
	sel := p.sel
	if p.find(sel) < 0 {
		sel = c.files[0].Path
	}
	p.pick(sel)
}

func (p *changesPane) step(d int) {
	i, n := p.find(p.sel), min(len(p.c.files), changesListMax)
	next := min(max(i+d, 0), n-1)
	if i < 0 || next == i {
		return
	}
	p.pick(p.c.files[next].Path)
	p.rows[p.sel].Reveal()
}

func (p *changesPane) find(path string) int {
	for i, fd := range p.c.files {
		if fd.Path == path {
			return i
		}
	}
	return -1
}

func (p *changesPane) findTail(abs string) int {
	if abs == "" {
		return -1
	}
	for i, fd := range p.c.files {
		if abs == fd.Path || strings.HasSuffix(abs, "/"+fd.Path) {
			return i
		}
	}
	return -1
}

func statusInfo(s byte) (string, string) {
	switch s {
	case 'A':
		return "Added", "$diffAdd"
	case 'D':
		return "Deleted", "$diffDel"
	case 'R':
		return "Renamed", "$stNeed"
	}
	return "Modified", "$accent"
}

func (p *changesPane) fileRow(fd repo.FileDiff, notes int) *fileItem {
	right := 8.0
	if notes > 0 {
		right += noteBadgeW(notes) + 6
	}
	return newFileItem(fd, 8, right, func() { p.pick(fd.Path) }, p.noteBadge(fd.Path, notes).Anchor(caution.A{Right: px(8), CenterY: px(0)}))
}

func fileFlag(fd repo.FileDiff) string {
	base := path.Base(fd.Path)
	switch {
	case generatedNames[base], strings.HasPrefix(fd.Path, "vendor/"), strings.Contains(fd.Path, "/vendor/"),
		strings.Contains(fd.Path, "node_modules/"), strings.HasSuffix(base, ".pb.go"), strings.HasSuffix(base, "_gen.go"),
		strings.HasSuffix(base, ".gen.go"), strings.HasSuffix(base, ".min.js"), strings.HasSuffix(base, ".min.css"),
		strings.HasSuffix(base, ".snap"):
		return "generated"
	case fd.TooLarge, fd.Added+fd.Deleted >= largeChange:
		return "large change"
	}
	return ""
}

const largeChange = 1000

var generatedNames = map[string]bool{
	"go.sum": true, "package-lock.json": true, "yarn.lock": true, "pnpm-lock.yaml": true, "Cargo.lock": true,
	"poetry.lock": true, "Gemfile.lock": true, "composer.lock": true, "uv.lock": true, "bun.lockb": true,
}

func flagSpans(fd repo.FileDiff) []caution.Span {
	if f := fileFlag(fd); f != "" {
		return []caution.Span{{Text: f, Color: "$stNeed"}, {Text: "  "}}
	}
	return nil
}

func fileStatW(fd repo.FileDiff) float64 {
	n := 0.0
	if f := fileFlag(fd); f != "" {
		n += textW(f+"  ", 11, false)
	}
	if fd.Binary {
		return textW("binary", 11, true) + n + 4
	}
	return textW(diffStat(fd.Added, fd.Deleted), 11, true) + n + 4
}

func fileStatSpans(fd repo.FileDiff) []caution.Span {
	stat := statSpans(fd.Added, fd.Deleted)
	if fd.Binary {
		stat = []caution.Span{{Text: "binary", Mono: true, Color: "$inkFaint"}}
	}
	return append(flagSpans(fd), stat...)
}

func fileStatNode(fd repo.FileDiff) *caution.RichTextNode {
	return caution.RichText(fileStatSpans(fd)...).FontSize(11)
}

func (p *changesPane) pick(path string) {
	i := p.find(path)
	if i < 0 {
		return
	}
	if old := p.rows[p.sel]; old != nil && p.sel != path {
		old.Bg("")
	}
	same := p.sel == path && p.dv.node.Parent() != nil
	p.sel = path
	if row := p.rows[path]; row != nil {
		row.Bg("$control")
	}
	fd := p.c.files[i]
	word, tok := statusInfo(fd.Status)
	title := fd.Path
	if fd.Status == 'R' && fd.OldPath != "" {
		title = fd.OldPath + " → " + fd.Path
	}
	notes := notesIn(p.c.notes, fd.Path)
	if sig := fmt.Sprintf("%s\x00%d", title, notes); sig != p.headSig || p.fileHead.NumKids() == 0 {
		p.headSig = sig
		p.headWord = caution.Label("").FontSize(11).Weight(650)
		p.headStat = statView{node: caution.RichText().FontSize(11)}
		p.fileHead.Clear()
		p.fileHead.Height(changesFileH).Kids(
			caution.HStack().Gap(10).Align("center").Anchor(caution.A{Left: px(14), Right: px(14), CenterY: px(0)}).Kids(
				p.headWord,
				caution.Label(title).FontSize(12).Mono().Clips().Grow(1),
				p.headStat.node,
				p.noteBadge(fd.Path, notes),
			),
		)
	}
	p.headWord.SetText(word).Color(tok)
	p.headStat.show(fd)
	switch {
	case fd.Binary:
		p.showBlob(fd)
	case fd.TooLarge:
		p.message("This diff is too large to show here. Open the file in your editor.")
	case len(fd.Lines) == 0 && fd.Status == 'R':
		p.message("Renamed without changes.")
	case len(fd.Lines) == 0:
		p.message("No line changes. Only the file's mode changed, or it is empty.")
	default:
		foot := ""
		if fd.More > 0 {
			foot = fmt.Sprintf("%d more lines not shown. Open the file in your editor to see the rest.", fd.More)
		}
		p.diffArea.SetKids(p.dv.node.Anchor(fill()), p.selBar)
		if same {
			p.dv.update(fd.Lines, foot, p.spots(fd))
			break
		}
		p.selected(nil)
		p.dv.setLines(fd.Lines, foot)
		p.dv.setNotes(p.spots(fd))
	}
	p.drawNotesButton()
}

func (p *changesPane) showBlob(fd repo.FileDiff) {
	l := p.blob.fetch(p.f.v, p.c, fd, func() {
		if p.isOpen() && p.sel == fd.Path {
			p.pick(fd.Path)
		}
	})
	switch {
	case l.pending:
		p.message("Reading the file…")
	case l.err != "":
		p.message(l.err)
	default:
		w, h := p.diffSize()
		p.blob.show(p.diffArea, fmt.Sprintf("%g\x00%g", w, h), func() caution.Node {
			return p.f.v.blobNode(fd, l.sides, w, h, nil)
		})
	}
}

func (p *changesPane) message(text string) {
	if text == "" {
		p.diffArea.SetKids()
		return
	}
	p.diffArea.SetKids(p.msg.SetText(text))
}

func changeTag() *caution.RichTextNode {
	return caution.RichText().FontSize(11).Width(0)
}

func (t *tile) showChanges(c changes, ok bool) {
	if !ok || c.noGit || c.err != "" || c.added+c.deleted == 0 {
		t.diff.SetSpans().Width(0)
		return
	}
	t.diff.SetSpans(statSpans(c.added, c.deleted)...).Width(textW(diffStat(c.added, c.deleted), 11, true) + 4)
}

func sameChanges(a, b changes) bool {
	a.took, b.took = 0, 0
	return reflect.DeepEqual(a, b)
}

func (v *View) changesReady(a *Agent) {
	c, ok := v.hub.changesOf(a)
	if !ok {
		return
	}
	if t := v.tiles[a]; t != nil {
		t.showChanges(c, ok)
	}
	if v.focus != nil && v.focus.a == a && v.focus.chg != nil {
		v.focus.chg.show(c)
		v.focus.refreshInline()
	}
	v.reviewSessionChanged(a)
}

func (v *View) toggleChanges() {
	if v.focus == nil {
		a := v.target()
		if a == nil || a == v.hub.Dispatcher {
			return
		}
		v.selectSession(a)
		v.showFocus(a)
	}
	if v.focus != nil && v.focus.chg != nil {
		v.focus.chg.toggle()
	}
}

func hunkAt(lines []repo.DiffLine, i int) []repo.DiffLine {
	end := i + 1
	for end < len(lines) && lines[end].Kind != '@' {
		end++
	}
	return lines[i:end]
}

func (p *changesPane) hunkActions(i int) []rowAction {
	fi := p.find(p.sel)
	if fi < 0 {
		return nil
	}
	fd := p.c.files[fi]
	if i >= len(fd.Lines) || fd.Lines[i].Kind != '@' {
		return nil
	}
	if _, ok := p.f.v.hub.reviewFor(p.f.a); !ok {
		return nil
	}
	hunk := hunkAt(fd.Lines, i)
	return []rowAction{{"Review", func() { p.f.v.reviewLines(p.f.a, fd.Path, hunk, false) }}}
}

func (p *changesPane) selected(lines []repo.DiffLine) {
	p.selBar.Clear()
	if _, ok := p.f.v.hub.reviewFor(p.f.a); !ok || len(lines) == 0 {
		p.selBar.Width(0)
		return
	}
	label := fmt.Sprintf("Review %d selected lines", len(lines))
	if len(lines) == 1 {
		label = "Review the selected line"
	}
	file := p.sel
	p.selBar.Width(textW(label, 13, false) + textW("Clear", 13, false) + 90).Kids(
		caution.HStack().Gap(8).Pad(8).Align("center").Anchor(fill()).Kids(
			caution.Button(label).Primary().OnClick(func() { p.f.v.reviewLines(p.f.a, file, lines, true) }),
			caution.Button("Clear").OnClick(func() { p.dv.clearSelection(); p.selected(nil) }),
		))
}
