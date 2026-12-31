package main

import (
	"math"
	"slices"

	"github.com/nullentropy/caution"
)

const (
	popInset = 24.0
	popBtn   = 18.0
)

type popEditor struct {
	v     *View
	ta    *caution.TextAreaNode
	btn   *caution.PanelNode
	glyph *caution.LabelNode

	box   *caution.PanelNode
	parts []caution.Node
	dock  nodeHolder
	host  nodeHolder
	pane  caution.Node
	top   float64
	foot  func() float64
	fit   func(cardH float64)

	d     *caution.DialogNode
	saved []caution.Node
}

func newPopEditor(v *View, ta *caution.TextAreaNode) *popEditor {
	p := &popEditor{v: v, ta: ta}
	p.glyph = icon(icExpand, 12, "$inkDim").Anchor(caution.A{CenterX: px(0), CenterY: px(0)})
	p.btn = caution.Panel().Width(popBtn).Height(popBtn).Radius(5).Tip("Expand the message box").OnClick(p.toggle).Kids(
		caution.Glass().HoverFill("$hover").Anchor(fill()),
		p.glyph)
	return p
}

func (p *popEditor) open() bool { return p != nil && p.d != nil }

func (p *popEditor) toggle() {
	if p.open() {
		p.collapse()
		return
	}
	p.expand()
}

func (p *popEditor) expand() {
	if p.open() || p.dock == nil || p.host == nil || p.v.s == nil {
		return
	}
	if p.v.popped != nil {
		p.v.popped.collapse()
	}
	p.saved = kidsOf(p.dock)
	p.box.Dock(caution.DockFill)
	inner := caution.Dock().Anchor(fill())
	p.d = caution.Dialog("").OnDismiss(p.collapse).Hidden(true).Kids(
		caution.Panel().Radius(10).Clips().Anchor(caution.A{Left: px(1), Right: px(1), Top: px(1), Bottom: px(1)}).Kids(inner))
	p.host.Add(p.d)
	setKids(inner, append(slices.Clone(p.parts), p.box))
	p.glyph.SetText(icCollapse)
	p.btn.Tip("Collapse the message box (Esc)")
	p.v.popped = p
	p.place()
	p.ta.Focus()
}

func (p *popEditor) place() {
	if !p.open() {
		return
	}
	d := p.d
	p.pane.Base().Bounds(func(x, y, w, h float64) {
		if p.d != d {
			return
		}
		vw, vh := p.v.s.Viewport()
		y, h = y+p.top, h-p.top-p.foot()
		cardH := max(0, h-2*popInset)
		d.CardSize(max(0, w-2*popInset), cardH).
			Anchor(caution.A{Left: px(x), Top: px(y), Right: px(vw - x - w), Bottom: px(vh - y - h)}).Hidden(false)
		if p.fit != nil {
			p.fit(cardH - 2)
		}
	})
}

func (p *popEditor) collapse() {
	if !p.open() {
		return
	}
	d := p.d
	p.d = nil
	p.box.Dock(caution.DockBottom)
	setKids(p.dock, p.saved)
	p.saved = nil
	d.Remove()
	if p.fit != nil {
		p.fit(0)
	}
	p.glyph.SetText(icExpand)
	p.btn.Tip("Expand the message box")
	if p.v.popped == p {
		p.v.popped = nil
	}
	p.ta.Focus()
}

func (v *View) rowsIn(h float64) int {
	if v.s == nil {
		return 2
	}
	_, big := v.s.MeasureText("Mg", 1400, caution.TextOpts{})
	line := big / 100
	adv := line + math.Round(line*0.25)
	return max(2, int((h-16-line)/adv)+1)
}
