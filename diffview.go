package main

import (
	"fmt"
	"math"
	"slices"
	"strconv"
	"switchboard/repo"

	caution "github.com/nullentropy/caution"
)

const (
	diffRowH  = 18.0
	diffFont  = 12.0
	diffCharW = diffFont * 0.6
	diffPadL  = 8.0
	diffBarW  = 6.0
	diffSeam  = 1.0
)

type diffRow struct {
	box, oldCell, newCell *caution.PanelNode
	old, new, sign, text  *caution.LabelNode
	mark                  *caution.PanelNode
	flag                  *caution.LabelNode
	act                   *caution.RichTextNode
	split                 *splitCells
}

type splitCells struct {
	lbg, rbg, seam *caution.PanelNode
	rsign, rtext   *caution.LabelNode
}

type noteSpot struct {
	id, text    string
	side        string
	from, after int
	kind, who   string
	acts        []rowAction
}

type rowAction struct {
	label string
	run   func()
}

type rowRef struct {
	src, spot int
	l, r      int
}

type diffView struct {
	node, rowsBox, thumb *caution.PanelNode
	markBox              *caution.PanelNode
	glass                *caution.GlassNode
	rows                 []diffRow
	src                  []repo.DiffLine
	lines                []repo.DiffLine
	refs                 []rowRef
	spots                []noteSpot
	marked               []bool
	starts               []bool
	cards                []*noteCard
	cardBox, rail        *caution.PanelNode
	railAt               string
	wrapW                float64
	sel                  [2]int
	cursor               [2]int
	split                bool
	dragging, grow       bool
	focus                string
	hunkNotes            map[int]int
	foot                 string
	numW, w, h, top      float64
	col, widest          int
	measure              func() (float64, float64)
	actions              func(src int) []rowAction
	onDismiss            func(id string)
	onTick               func(id string)
	onLink               func(target string)
	onSelect             func(lines []repo.DiffLine)
	laid                 [5]float64
}

func newDiffView() *diffView {
	d := &diffView{}
	d.rowsBox = caution.Panel().NoFade().Anchor(caution.A{Left: px(0), Right: px(0), Top: px(0)})
	d.markBox = caution.Panel().NoFade().Anchor(caution.A{Left: px(0), Right: px(0), Top: px(0)})
	d.thumb = caution.Panel().Width(diffBarW).Radius(3).Bg("$edge")
	d.glass = d.pointer(caution.Glass().Anchor(fill()).OnWheel(func(_, _, dx, dy float64) { d.scrollBy(dx, dy) }))
	d.node = caution.Panel().Bg("$codeBg").Clips().Kids(d.rowsBox, d.markBox, d.glass, d.thumb)
	d.sel, d.cursor = [2]int{-1, -1}, [2]int{-1, -1}
	return d
}

func (d *diffView) pointer(g *caution.GlassNode) *caution.GlassNode {
	return g.OnPick(func(x, y float64, _ caution.Node) { d.press(x, y) }).
		OnDragTo(func(_, y float64) { d.drag(y) }).
		OnDrop(func(_, y float64) { d.drop(y) })
}

func (d *diffView) still() {
	d.glass.Remove()
	d.glass = d.pointer(caution.Glass().Anchor(fill()))
	d.node.Add(d.glass)
}

func (d *diffView) setLines(lines []repo.DiffLine, foot string) {
	d.spots, d.focus = nil, ""
	d.top, d.col = 0, 0
	d.sel, d.dragging, d.cursor = [2]int{-1, -1}, false, [2]int{-1, -1}
	d.load(lines, foot)
	d.expand()
	d.bind()
}

func (d *diffView) load(lines []repo.DiffLine, foot string) {
	d.src, d.foot = lines, foot
	most := 0
	d.widest = 0
	for _, l := range lines {
		most = max(most, l.Old, l.New)
		d.widest = max(d.widest, len([]rune(expandTabs(l.Text))))
	}
	d.numW = float64(len(strconv.Itoa(max(most, 99))))*diffCharW + 12
	if most == 0 {
		d.numW = 0
	}
}

func (d *diffView) setNotes(spots []noteSpot) {
	d.spots = spots
	d.sel, d.dragging = [2]int{-1, -1}, false
	d.noteBox()
	d.expand()
	d.bind()
}

func (d *diffView) noteBox() {
	if len(d.spots) > 0 && d.cardBox == nil {
		d.cardBox = caution.Panel().Anchor(fill())
		d.rail = caution.Panel().Width(noteTickH).Anchor(caution.A{Right: px(0), Top: px(0), Bottom: px(0)})
		d.node.Insert(1, d.cardBox)
		d.node.Add(d.rail)
	}
}

func (d *diffView) update(lines []repo.DiffLine, foot string, spots []noteSpot) {
	if slices.Equal(lines, d.src) && foot == d.foot && spotsKey(spots) == spotsKey(d.spots) {
		return
	}
	old := d.src
	type seen struct {
		src int
		off float64
	}
	var view []seen
	for n := d.first(); n < len(d.lines) && len(view) < d.visibleRows(); n++ {
		if s := d.refs[n].src; s >= 0 {
			view = append(view, seen{s, d.top - float64(n)*diffRowH})
		}
	}
	sel, cur := [2]int{-1, -1}, d.cursor[0]
	if d.sel[0] >= 0 {
		sel = [2]int{d.refs[d.sel[0]].src, d.refs[d.sel[1]].src}
	}
	d.load(lines, foot)
	d.spots = spots
	d.noteBox()
	d.expand()
	for _, s := range view {
		if n := d.rowOfSrc(moved(old, lines, s.src)); n >= 0 {
			d.top = float64(n)*diffRowH + s.off
			break
		}
	}
	d.sel = [2]int{d.rowOfSrc(moved(old, lines, sel[0])), d.rowOfSrc(moved(old, lines, sel[1]))}
	if d.sel[0] < 0 || d.sel[1] < 0 {
		d.sel, d.dragging = [2]int{-1, -1}, false
		if sel[0] >= 0 && d.onSelect != nil {
			d.onSelect(nil)
		}
	}
	d.cursor = [2]int{-1, -1}
	if at := moved(old, lines, cur); at >= 0 {
		for _, r := range changeRuns(lines) {
			if at >= r[0] && at <= r[1] {
				d.cursor = r
			}
		}
	}
	if d.grow {
		d.node.Height(d.contentH())
	}
	d.bind()
}

func moved(old, now []repo.DiffLine, i int) int {
	if i < 0 || i >= len(old) {
		return -1
	}
	l, at, best := old[i], -1, [2]int{math.MaxInt, math.MaxInt}
	for j, m := range now {
		if m.Kind != l.Kind || m.Text != l.Text || l.Kind != '+' && m.Old != l.Old {
			continue
		}
		if g := [2]int{max(m.New-l.New, l.New-m.New), max(j-i, i-j)}; g[0] < best[0] || g[0] == best[0] && g[1] < best[1] {
			at, best = j, g
		}
	}
	return at
}

func (d *diffView) setSplit(on bool) {
	if d.split == on {
		return
	}
	d.split = on
	for _, r := range d.rows {
		r.box.Remove()
	}
	d.rows, d.laid = nil, [5]float64{}
	d.sel, d.dragging = [2]int{-1, -1}, false
	d.expand()
	d.bind()
}

func (d *diffView) pairs() [][2]int {
	out := make([][2]int, 0, len(d.src))
	for i := 0; i < len(d.src); {
		if !d.split || d.src[i].Kind != '-' && d.src[i].Kind != '+' {
			out = append(out, [2]int{i, i})
			i++
			continue
		}
		var dels, adds []int
		for ; i < len(d.src) && d.src[i].Kind == '-'; i++ {
			dels = append(dels, i)
		}
		for ; i < len(d.src) && d.src[i].Kind == '+'; i++ {
			adds = append(adds, i)
		}
		for k := range max(len(dels), len(adds)) {
			p := [2]int{-1, -1}
			if k < len(dels) {
				p[0] = dels[k]
			}
			if k < len(adds) {
				p[1] = adds[k]
			}
			out = append(out, p)
		}
	}
	return out
}

func (ref rowRef) has(i int) bool { return i >= 0 && (ref.l == i || ref.r == i) }

func (d *diffView) expand() {
	d.wrapW = d.cardW()
	was := map[string]*noteCard{}
	for _, c := range d.cards {
		was[c.key] = c
	}
	d.cards = nil
	d.marked = make([]bool, len(d.src))
	d.starts = make([]bool, len(d.src))
	after := map[int][]int{}
	for k, sp := range d.spots {
		for i := max(sp.from, 0); i <= sp.after && i < len(d.src); i++ {
			d.marked[i] = true
		}
		if sp.from >= 0 && sp.from < len(d.src) {
			d.starts[sp.from] = true
		}
		after[sp.after] = append(after[sp.after], k)
	}
	d.hunkNotes = map[int]int{}
	head := -1
	for i, l := range d.src {
		if l.Kind == '@' {
			head = i
		}
		if head >= 0 {
			d.hunkNotes[head] += len(after[i])
		}
	}
	d.lines = make([]repo.DiffLine, 0, len(d.src)+2*len(d.spots))
	d.refs = make([]rowRef, 0, cap(d.lines))
	rowOf := make([]int, len(d.src))
	for _, p := range d.pairs() {
		main := p[0]
		if main < 0 {
			main = p[1]
		}
		row := len(d.lines)
		d.lines = append(d.lines, d.src[main])
		d.refs = append(d.refs, rowRef{src: main, spot: -1, l: p[0], r: p[1]})
		for k, i := range p {
			if i < 0 || k == 1 && p[0] == i {
				continue
			}
			rowOf[i] = row
			for _, s := range after[i] {
				c := d.card(d.spots[s], d.wrapW, was)
				c.from, c.first = rowOf[max(d.spots[s].from, 0)], len(d.lines)
				d.cards = append(d.cards, c)
				for range c.rows {
					d.lines = append(d.lines, repo.DiffLine{Kind: 'n'})
					d.refs = append(d.refs, rowRef{src: -1, spot: s, l: -1, r: -1})
				}
			}
		}
	}
}

func (d *diffView) fit() {
	if d.measure != nil {
		d.w, d.h = d.measure()
	}
	if len(d.spots) > 0 && d.cardW() != d.wrapW {
		d.expand()
		if d.grow {
			d.node.Height(d.contentH())
		}
	}
	d.ensureRows()
	d.clampTop()
}

func (d *diffView) total() int {
	if d.foot != "" {
		return len(d.lines) + 1
	}
	return len(d.lines)
}

func (d *diffView) contentH() float64 { return float64(d.total()) * diffRowH }

func (d *diffView) visibleRows() int {
	return int(math.Ceil(d.h/diffRowH)) + 1
}

func (d *diffView) half() float64 {
	if !d.split {
		return 0
	}
	return math.Floor((d.w - d.gutterW() - diffBarW) / 2)
}

func (d *diffView) ensureRows() {
	want := min(d.visibleRows(), d.total())
	for len(d.rows) < want {
		mono := func() *caution.LabelNode { return caution.Label("").FontSize(diffFont).Mono() }
		r := diffRow{
			old: mono(), new: mono(), sign: mono(), text: mono(),
			flag: icon("", 12, "$accent"),
			act:  caution.RichText().FontSize(12),
			mark: caution.Panel().Width(0).Bg("$accent"),
		}
		r.oldCell = caution.Panel().Kids(r.old.Anchor(caution.A{Right: px(6), CenterY: px(-diffSeam / 2)}))
		r.newCell = caution.Panel().Kids(r.new.Anchor(caution.A{Right: px(6), CenterY: px(-diffSeam / 2)}))
		r.box = caution.Panel().Height(diffRowH + diffSeam).Clips()
		if d.split {
			r.split = &splitCells{lbg: caution.Panel(), rbg: caution.Panel(), seam: caution.Panel().Bg("$edgeSoft"), rsign: mono(), rtext: mono()}
			r.box.Kids(r.split.lbg, r.split.rbg, r.split.seam)
		}
		r.box.Kids(r.oldCell, r.newCell, r.sign, r.text)
		if r.split != nil {
			r.box.Kids(r.split.rsign, r.split.rtext)
		}
		r.box.Kids(r.act, r.flag)
		d.rows = append(d.rows, r)
		d.rowsBox.Add(r.box)
		d.markBox.Add(r.mark)
	}
	for len(d.rows) > want {
		d.rows[len(d.rows)-1].box.Remove()
		d.rows[len(d.rows)-1].mark.Remove()
		d.rows = d.rows[:len(d.rows)-1]
	}
	g, half := d.gutterW(), d.half()
	laid := [5]float64{float64(len(d.rows)), d.numW, g, half, 0}
	if d.split {
		laid[4] = d.w
	}
	if d.laid == laid {
		return
	}
	d.laid = laid
	at := func(left float64) caution.A { return caution.A{Left: px(left), CenterY: px(-diffSeam / 2)} }
	col := func(left float64) caution.A { return caution.A{Left: px(left), Top: px(0), Bottom: px(0)} }
	for i, r := range d.rows {
		r.box.Anchor(caution.A{Left: px(0), Right: px(0), Top: px(float64(i) * diffRowH)})
		r.act.Anchor(caution.A{Right: px(diffBarW + 8), CenterY: px(-diffSeam / 2)})
		r.flag.Anchor(at(6))
		r.mark.Anchor(caution.A{Left: px(0), Top: px(float64(i) * diffRowH)})
		s := r.split
		if s == nil {
			r.oldCell.Anchor(col(g)).Width(d.numW)
			r.newCell.Anchor(col(g + d.numW)).Width(d.numW)
			r.sign.Anchor(at(g + 2*d.numW + diffPadL))
			r.text.Anchor(at(g + 2*d.numW + diffPadL + 2*diffCharW))
			continue
		}
		s.lbg.Anchor(col(g)).Width(half)
		s.rbg.Anchor(col(g + half)).Width(max(0, d.w-g-half))
		s.seam.Anchor(col(g + half))
		r.oldCell.Anchor(col(g)).Width(d.numW)
		r.sign.Anchor(at(g + d.numW + diffPadL))
		r.text.Anchor(at(g + d.numW + diffPadL + 2*diffCharW))
		r.newCell.Anchor(col(g + half)).Width(d.numW)
		s.rsign.Anchor(at(g + half + d.numW + diffPadL))
		s.rtext.Anchor(at(g + half + d.numW + diffPadL + 2*diffCharW))
	}
	d.rowsBox.Height(float64(len(d.rows)) * diffRowH)
	d.markBox.Height(float64(len(d.rows)) * diffRowH)
}

func (d *diffView) maxTop() float64 { return max(0, d.contentH()-d.h) }

func (d *diffView) textCols() int {
	if d.split {
		return max(8, int((d.half()-d.numW-diffPadL-2*diffCharW-4)/diffCharW))
	}
	return d.fullCols()
}

func (d *diffView) fullCols() int {
	return max(8, int((d.w-d.gutterW()-2*d.numW-diffPadL-2*diffCharW-diffBarW)/diffCharW))
}

func (d *diffView) clampTop() {
	d.top = min(max(d.top, 0), d.maxTop())
	d.col = min(max(d.col, 0), max(0, d.widest-d.textCols()+4))
}

func (d *diffView) scrollBy(dx, dy float64) {
	top, col := d.top, d.col
	d.top += dy
	d.col += int(math.Round(dx / diffCharW))
	d.fit()
	if top != d.top || col != d.col {
		d.bind()
	}
}

func (d *diffView) first() int { return int(d.top / diffRowH) }

func (d *diffView) bind() {
	d.fit()
	first := d.first()
	at := caution.A{Left: px(0), Right: px(0), Top: px(-math.Mod(d.top, diffRowH))}
	d.rowsBox.Anchor(at)
	d.markBox.Anchor(at)
	cols := d.textCols()
	tones := make([]string, len(d.rows))
	for i, r := range d.rows {
		n := first + i
		switch {
		case n < len(d.lines) && d.split && d.refs[n].spot < 0:
			d.paintSplit(r, d.refs[n], cols)
			tones[i] = d.decorate(r, n)
		case n < len(d.lines):
			d.paint(r, d.lines[n], cols)
			tones[i] = d.decorate(r, n)
		case n == len(d.lines) && d.foot != "":
			d.paint(r, repo.DiffLine{Kind: '~', Text: d.foot}, cols)
			tones[i] = d.decorate(r, -1)
		default:
			d.paint(r, repo.DiffLine{Kind: 0}, cols)
			tones[i] = d.decorate(r, -1)
		}
	}
	for i, r := range d.rows {
		if tones[i] == "" || i > 0 && tones[i-1] == tones[i] {
			r.mark.Width(0)
			continue
		}
		j := i + 1
		for j < len(tones) && tones[j] == tones[i] {
			j++
		}
		r.mark.Width(3).Bg(tones[i]).Height(float64(j-i) * diffRowH)
	}
	d.placeThumb()
	d.placeCards()
	d.placeTicks()
}

func (d *diffView) placeThumb() {
	ch := d.contentH()
	if ch <= d.h || d.h <= 0 {
		d.thumb.Height(0)
		return
	}
	th := max(24, d.h*d.h/ch)
	y := (d.h - th) * d.top / d.maxTop()
	d.thumb.Height(th).Anchor(caution.A{Right: px(1), Top: px(y)})
}

func lineNo(n int) string {
	if n <= 0 {
		return ""
	}
	return strconv.Itoa(n)
}

func diffStyle(kind byte) (bg, gutter, ink string) {
	switch kind {
	case '+':
		return "$diffAddBg", "$diffAdd", "$ink"
	case '-':
		return "$diffDelBg", "$diffDel", "$ink"
	case '@':
		return "$panelAlt", "$inkFaint", "$inkFaint"
	case '\\', '~':
		return "$codeBg", "$inkFaint", "$inkFaint"
	}
	return "$codeBg", "$inkFaint", "$ink"
}

func (d *diffView) paint(r diffRow, l repo.DiffLine, cols int) {
	bg, gutter, ink := diffStyle(l.Kind)
	r.box.Bg(bg)
	if s := r.split; s != nil {
		s.lbg.Bg("")
		s.rbg.Bg("")
		s.seam.Width(0)
		s.rsign.SetText("")
		s.rtext.SetText("")
	}
	old, nw, sign := lineNo(l.Old), lineNo(l.New), ""
	text := l.Text
	switch l.Kind {
	case '+', '-':
		sign = string(l.Kind)
	case '@', '~':
		old, nw = "", ""
	case 0, 'n':
		old, nw, text = "", "", ""
	}
	r.old.SetText(old).Color(gutter)
	r.new.SetText(nw).Color(gutter)
	r.sign.SetText(sign).Color(gutter)
	if l.Kind == '@' || l.Kind == '~' {
		r.text.SetText(sliceCols(text, 0, d.fullCols())).Color(ink)
		return
	}
	r.text.SetText(sliceCols(expandTabs(text), d.col, cols)).Color(ink)
}

func (d *diffView) paintSplit(r diffRow, ref rowRef, cols int) {
	if ref.l == ref.r && d.src[ref.l].Kind != ' ' {
		d.paint(r, d.src[ref.l], cols)
		return
	}
	r.box.Bg("")
	r.split.seam.Width(1)
	side := func(i int, bg *caution.PanelNode, num, sign, text *caution.LabelNode, newSide bool) {
		if i < 0 {
			bg.Bg("$panelAlt")
			num.SetText("")
			sign.SetText("")
			text.SetText("")
			return
		}
		l := d.src[i]
		fill, gutter, ink := diffStyle(l.Kind)
		bg.Bg(fill)
		n := l.Old
		if newSide {
			n = l.New
		}
		num.SetText(lineNo(n)).Color(gutter)
		s := ""
		if l.Kind == '+' || l.Kind == '-' {
			s = string(l.Kind)
		}
		sign.SetText(s).Color(gutter)
		text.SetText(sliceCols(expandTabs(l.Text), d.col, cols)).Color(ink)
	}
	side(ref.l, r.split.lbg, r.old, r.sign, r.text, false)
	side(ref.r, r.split.rbg, r.new, r.split.rsign, r.split.rtext, true)
}

func sliceCols(s string, from, n int) string {
	rs := []rune(s)
	if from >= len(rs) {
		return ""
	}
	rs = rs[from:]
	if len(rs) > n {
		return string(rs[:max(n-1, 0)]) + "…"
	}
	return string(rs)
}

func diffStat(added, deleted int) string {
	return fmt.Sprintf("+%d −%d", added, deleted)
}

func (d *diffView) inCursor(ref rowRef) bool {
	lo, hi := d.cursor[0], d.cursor[1]
	in := func(i int) bool { return i >= 0 && lo >= 0 && i >= lo && i <= hi }
	return in(ref.l) || in(ref.r)
}

func (d *diffView) decorate(r diffRow, n int) string {
	flag, mark, cur, acts := "", false, false, ""
	var marker []caution.Span
	if n >= 0 {
		ref := d.refs[n]
		switch {
		case ref.spot >= 0:
			mark = true
		case ref.l >= 0 && d.marked[ref.l] || ref.r >= 0 && d.marked[ref.r]:
			mark = true
			if ref.l >= 0 && d.starts[ref.l] || ref.r >= 0 && d.starts[ref.r] {
				flag = icNote
			}
		default:
			cur = d.inCursor(ref)
		}
		if ref.src >= 0 && d.lines[n].Kind == '@' {
			marker = noteSpans(d.hunkNotes[ref.src])
		}
		if d.selected(n) {
			r.box.Bg("$control")
			if s := r.split; s != nil {
				s.lbg.Bg("$control")
				s.rbg.Bg("$control")
			}
		}
		for i, a := range d.rowActions(n) {
			if i > 0 {
				acts += actGap
			}
			acts += a.label
		}
	}
	r.flag.SetText(flag)
	if acts != "" && len(marker) > 0 {
		marker = append(marker, caution.Span{Text: actGap})
	}
	if acts != "" {
		marker = append(marker, caution.Span{Text: acts, Color: "$accent"})
	}
	r.act.SetSpans(marker...)
	if n >= 0 && d.lines[n].Kind == '@' && len(marker) > 0 {
		room := spansW(marker, diffFont) + 2*diffPadL
		r.text.SetText(sliceCols(d.lines[n].Text, 0, max(0, d.fullCols()-int(math.Ceil(room/diffCharW)))))
	}
	switch {
	case mark:
		return "$accent"
	case cur:
		return "$inkFaint"
	}
	return ""
}

const actGap = "    "

func (d *diffView) rowActions(n int) []rowAction {
	if n < 0 || n >= len(d.refs) {
		return nil
	}
	ref := d.refs[n]
	if ref.spot >= 0 {
		return nil
	}
	if d.actions == nil {
		return nil
	}
	return d.actions(ref.src)
}

func (d *diffView) rowAt(y float64) int { return int((d.top + y) / diffRowH) }

func (d *diffView) hitAction(n int, x float64) func() {
	acts := d.rowActions(n)
	label := ""
	for i, a := range acts {
		if i > 0 {
			label += actGap
		}
		label += a.label
	}
	left := d.w - diffBarW - 8 - textW(label, 12, false)
	for _, a := range acts {
		w := textW(a.label, 12, false)
		if x >= left-4 && x <= left+w+4 {
			return a.run
		}
		left += w + textW(actGap, 12, false)
	}
	return nil
}

func isCode(l repo.DiffLine) bool { return l.Kind == '+' || l.Kind == '-' || l.Kind == ' ' }

func (d *diffView) press(x, y float64) {
	if run := d.hitCard(x, y); run != nil {
		run()
		return
	}
	n := d.rowAt(y)
	if run := d.hitAction(n, x); run != nil {
		run()
		return
	}
	if n < len(d.lines) && isCode(d.lines[n]) {
		d.sel, d.dragging = [2]int{n, n}, true
	} else {
		d.sel, d.dragging = [2]int{-1, -1}, false
	}
	d.bind()
	if !d.dragging && d.onSelect != nil {
		d.onSelect(nil)
	}
}

func (d *diffView) drag(y float64) {
	if !d.dragging {
		return
	}
	n := min(max(d.rowAt(y), 0), len(d.lines)-1)
	if n != d.sel[1] {
		d.sel[1] = n
		d.bind()
	}
}

func (d *diffView) drop(y float64) {
	if !d.dragging {
		return
	}
	d.drag(y)
	d.dragging = false
	if d.onSelect != nil {
		d.onSelect(d.selection())
	}
}

func (d *diffView) selected(n int) bool {
	lo, hi := min(d.sel[0], d.sel[1]), max(d.sel[0], d.sel[1])
	return lo >= 0 && n >= lo && n <= hi && isCode(d.lines[n])
}

func (d *diffView) selection() []repo.DiffLine {
	var at []int
	for n := range d.lines {
		if !d.selected(n) {
			continue
		}
		for _, i := range []int{d.refs[n].l, d.refs[n].r} {
			if i >= 0 && isCode(d.src[i]) && !slices.Contains(at, i) {
				at = append(at, i)
			}
		}
	}
	slices.Sort(at)
	out := make([]repo.DiffLine, len(at))
	for k, i := range at {
		out[k] = d.src[i]
	}
	return out
}

func (d *diffView) clearSelection() {
	d.sel, d.dragging = [2]int{-1, -1}, false
	d.bind()
}

func (d *diffView) rowOfSrc(i int) int {
	for n, ref := range d.refs {
		if ref.has(i) {
			return n
		}
	}
	return -1
}

func (d *diffView) setCursor(lo, hi int) {
	d.cursor = [2]int{lo, hi}
	d.scrollTo(lo, hi)
}

func (d *diffView) selectSrc(lo, hi int) {
	top, bottom := d.rowOfSrc(lo), d.rowOfSrc(hi)
	if top < 0 || bottom < 0 {
		return
	}
	d.sel = [2]int{top, bottom}
	d.scrollTo(lo, hi)
}

func (d *diffView) scrollTo(lo, hi int) {
	d.fit()
	top, bottom := d.rowOfSrc(lo), d.rowOfSrc(hi)
	if top >= 0 && bottom >= 0 {
		y0, y1 := float64(top)*diffRowH, float64(bottom+1)*diffRowH
		if y0 < d.top || y1 > d.top+d.h {
			d.top = max(0, y0-d.h/3)
		}
	}
	d.bind()
}
