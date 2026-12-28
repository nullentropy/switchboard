package main

import (
	"github.com/nullentropy/caution"

	"switchboard/platform"
)

const (
	longRows    = 3
	longMaxRows = 10
	longGutter  = 34.0
)

func popOutKey() string { return comboLabel(normCombo(platform.ModKey + "+enter")) }

func (v *View) longText(title, value, placeholder string) (*caution.PanelNode, *caution.TextAreaNode) {
	ta := caution.TextArea(value).Rows(longRows).MaxRows(longMaxRows).Placeholder(placeholder).OnInput(func(string) {})
	box := caution.Panel().Height(76)
	ta.OnHeight(func(h float64) { box.Height(h) })
	open := func() { v.popOut(title, placeholder, ta) }
	ta.OnSubmit(func(string) { open() })
	box.Kids(
		ta.Anchor(caution.A{Left: px(0), Right: px(longGutter), Top: px(0), Bottom: px(0)}),
		caution.Panel().Width(28).Height(28).Radius(6).Anchor(caution.A{Right: px(0), Top: px(2)}).
			Tip("Open in a larger editor ("+popOutKey()+")").OnClick(open).Kids(
			caution.Glass().HoverFill("$hover").Anchor(fill()),
			icon(icExpand, 14, "$inkDim").Anchor(caution.A{CenterX: px(0), CenterY: px(0)})))
	return box, ta
}

func (v *View) popOut(title, placeholder string, field *caution.TextAreaNode) {
	host := v.dialog
	if host == nil {
		return
	}
	vw, vh := v.bodySize()
	w, h := min(900.0, vw-80), min(760.0, vh-48)
	ed := caution.TextArea(valueOf(field)).Rows(longMaxRows).FontSize(14).Placeholder(placeholder).OnInput(func(string) {})
	d := caution.Dialog(title).CardSize(w, h).Anchor(caution.A{Left: px(0), Right: px(0), Top: px(v.bodyTop()), Bottom: px(0)})
	done := func() {
		d.Remove()
		field.Focus()
	}
	save := func() {
		field.SetValueNow(valueOf(ed))
		done()
	}
	ed.OnSubmit(func(string) { save() }).NavKeys().OnDismiss(done)
	d.OnDismiss(done).Kids(
		ed.Anchor(caution.A{Left: px(20), Right: px(20), Top: px(16), Bottom: px(64)}),
		caution.Label(popOutKey()+" saves. Esc discards.").FontSize(12).Color("$inkFaint").
			Anchor(caution.A{Left: px(20), Bottom: px(27)}),
		caution.HStack().Gap(8).Anchor(caution.A{Right: px(20), Bottom: px(20)}).Kids(
			caution.Button("Cancel").OnClick(done),
			caution.Button("Save").Primary().OnClick(save)))
	host.Add(d)
	ed.Focus()
}
