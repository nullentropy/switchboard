package main

import (
	"fmt"
	"math"
	"strconv"

	caution "github.com/nullentropy/caution"
)

const (
	diffRowH  = 18.0
	diffFont  = 12.0
	diffCharW = diffFont * 0.6
	diffPadL  = 8.0
	diffBarW  = 6.0
)

type diffRow struct {
	box, oldCell, newCell, old, new, sign, text *caution.Node
}

type diffView struct {
	node, rowsBox, thumb *caution.Node
	glass                *caution.Node
	rows                 []diffRow
	lines                []diffLine
	foot                 string
	numW, w, h, top      float64
	col, widest          int
	measure              func() (float64, float64)
	laid                 [2]float64
}

func newDiffView() *diffView {
	d := &diffView{}
	d.rowsBox = caution.Panel().Anchor(caution.A{Left: px(0), Right: px(0), Top: px(0)})
	d.thumb = caution.Panel().W(diffBarW).Radius(3).Bg("$edge")
	d.glass = caution.Glass().Anchor(fill()).OnWheel(func(_, _, dx, dy float64) { d.scrollBy(dx, dy) })
	d.node = caution.Panel().Bg("$codeBg").Clips().Kids(d.rowsBox, d.glass, d.thumb)
	return d
}

func (d *diffView) still() { d.glass.Remove() }

func (d *diffView) setLines(lines []diffLine, foot string) {
	d.lines, d.foot = lines, foot
	d.top, d.col = 0, 0
	most := 0
	d.widest = 0
	for _, l := range lines {
		most = max(most, l.old, l.new)
		d.widest = max(d.widest, len([]rune(expandTabs(l.text))))
	}
	d.numW = float64(len(strconv.Itoa(max(most, 99))))*diffCharW + 12
	if most == 0 {
		d.numW = 0
	}
	d.bind()
}

func (d *diffView) fit() {
	if d.measure != nil {
		d.w, d.h = d.measure()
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

func (d *diffView) ensureRows() {
	want := min(d.visibleRows(), d.total())
	for len(d.rows) < want {
		r := diffRow{
			old:  caution.Label("").FontSize(diffFont).Mono(),
			new:  caution.Label("").FontSize(diffFont).Mono(),
			sign: caution.Label("").FontSize(diffFont).Mono(),
			text: caution.Label("").FontSize(diffFont).Mono(),
		}
		r.oldCell = caution.Panel().Kids(r.old.Anchor(caution.A{Right: px(6), CenterY: px(0)}))
		r.newCell = caution.Panel().Kids(r.new.Anchor(caution.A{Right: px(6), CenterY: px(0)}))
		r.box = caution.Panel().H(diffRowH).Clips().Kids(r.oldCell, r.newCell, r.sign, r.text)
		d.rows = append(d.rows, r)
		d.rowsBox.Add(r.box)
	}
	for len(d.rows) > want {
		d.rows[len(d.rows)-1].box.Remove()
		d.rows = d.rows[:len(d.rows)-1]
	}
	if d.laid == [2]float64{float64(len(d.rows)), d.numW} {
		return
	}
	d.laid = [2]float64{float64(len(d.rows)), d.numW}
	for i, r := range d.rows {
		r.box.Anchor(caution.A{Left: px(0), Right: px(0), Top: px(float64(i) * diffRowH)})
		r.oldCell.Anchor(caution.A{Left: px(0), Top: px(0), Bottom: px(0)}).W(d.numW)
		r.newCell.Anchor(caution.A{Left: px(d.numW), Top: px(0), Bottom: px(0)}).W(d.numW)
		r.sign.Anchor(caution.A{Left: px(2*d.numW + diffPadL), CenterY: px(0)})
		r.text.Anchor(caution.A{Left: px(2*d.numW + diffPadL + 2*diffCharW), CenterY: px(0)})
	}
	d.rowsBox.H(float64(len(d.rows)) * diffRowH)
}

func (d *diffView) maxTop() float64 { return max(0, d.contentH()-d.h) }

func (d *diffView) textCols() int {
	return max(8, int((d.w-2*d.numW-diffPadL-2*diffCharW-diffBarW)/diffCharW))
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
	d.rowsBox.Anchor(caution.A{Left: px(0), Right: px(0), Top: px(-math.Mod(d.top, diffRowH))})
	cols := d.textCols()
	for i, r := range d.rows {
		n := first + i
		switch {
		case n < len(d.lines):
			d.paint(r, d.lines[n], cols)
		case n == len(d.lines) && d.foot != "":
			d.paint(r, diffLine{kind: '~', text: d.foot}, cols)
		default:
			d.paint(r, diffLine{kind: 0}, cols)
		}
	}
	d.placeThumb()
}

func (d *diffView) placeThumb() {
	ch := d.contentH()
	if ch <= d.h || d.h <= 0 {
		d.thumb.H(0)
		return
	}
	th := max(24, d.h*d.h/ch)
	y := (d.h - th) * d.top / d.maxTop()
	d.thumb.H(th).Anchor(caution.A{Right: px(1), Top: px(y)})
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

func (d *diffView) paint(r diffRow, l diffLine, cols int) {
	bg, gutter, ink := diffStyle(l.kind)
	r.box.Bg(bg)
	old, nw, sign := lineNo(l.old), lineNo(l.new), ""
	text := l.text
	switch l.kind {
	case '+', '-':
		sign = string(l.kind)
	case '@', '~':
		old, nw = "", ""
	case 0:
		old, nw, text = "", "", ""
	}
	r.old.SetText(old).SetColor(gutter)
	r.new.SetText(nw).SetColor(gutter)
	r.sign.SetText(sign).SetColor(gutter)
	if l.kind == '@' || l.kind == '~' {
		r.text.SetText(sliceCols(text, 0, cols)).SetColor(ink)
		return
	}
	r.text.SetText(sliceCols(expandTabs(text), d.col, cols)).SetColor(ink)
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
