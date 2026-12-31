package main

import (
	caution "github.com/nullentropy/caution"
)

type hyprfocus struct {
	on, openedForIt bool
	layer           *caution.PanelNode
}

type leadRow struct {
	owner        any
	back, titles caution.Node
	titlesRight  float64
}

func (r leadRow) place(top *caution.PanelNode, lead float64) {
	top.WindowDrag(lead > 0)
	r.back.Base().Anchor(caution.A{Left: px(headEdge + lead), CenterY: px(0)})
	r.titles.Base().Anchor(caution.A{Left: px(headLeft + lead), Right: px(r.titlesRight), CenterY: px(0)})
}

func (v *View) leadTop(owner any, top *caution.PanelNode, back, titles caution.Node, titlesRight float64) *caution.PanelNode {
	if v.leadRows == nil {
		v.leadRows = map[*caution.PanelNode]leadRow{}
	}
	r := leadRow{owner, back, titles, titlesRight}
	v.leadRows[top] = r
	r.place(top, v.focusLead())
	return top.Kids(back, titles)
}

func (v *View) setTitlesRight(top *caution.PanelNode, right float64) {
	r := v.leadRows[top]
	r.titlesRight = right
	v.leadRows[top] = r
	r.place(top, v.focusLead())
}

func (v *View) dropLeadRows(owner any) {
	for top, r := range v.leadRows {
		if r.owner == owner {
			delete(v.leadRows, top)
		}
	}
}

func (v *View) applyLead() {
	lead := v.focusLead()
	if v.focus != nil {
		v.focus.setLead(lead)
	}
	for top, r := range v.leadRows {
		r.place(top, lead)
	}
}

func (f *focusView) setLead(lead float64) {
	f.head.lead = lead
	f.head.top.WindowDrag(lead > 0)
	f.fitHead()
}

func (f *focusView) refocusComposer() {
	if f.a.Status().State != NeedsYou {
		f.composer.Focus()
	}
}

func (v *View) focusLead() float64 {
	if v.hypr.on {
		return v.titleInset()
	}
	return 0
}

func (v *View) toggleHyprfocus() {
	switch {
	case v.hypr.on:
		v.leaveHyprfocus()
	case v.focus != nil:
		v.enterHyprfocus(false)
	case v.sel != nil:
		v.openFocus(v.sel)
		v.enterHyprfocus(true)
	}
}

func (v *View) enterHyprfocus(openedForIt bool) {
	if v.focus == nil || v.hypr.on {
		return
	}
	v.hypr = hyprfocus{on: true, openedForIt: openedForIt, layer: caution.Panel().Bg("$bg").Anchor(fill())}
	v.setChromeHidden(true)
	v.body.Add(v.hypr.layer)
	v.hypr.layer.Add(v.focus.node)
	v.applyLead()
	v.focus.measureHead()
	v.focus.refocusComposer()
	if v.dialog != nil {
		v.body.Add(v.dialog)
	}
	v.fitDialog()
}

func (v *View) leaveHyprfocus() {
	if !v.hypr.on {
		return
	}
	openedForIt := v.hypr.openedForIt
	v.restoreChrome()
	if openedForIt {
		v.closeFocus()
	}
}

func (v *View) restoreChrome() {
	layer := v.hypr.layer
	v.hypr = hyprfocus{}
	v.setChromeHidden(false)
	v.applyLead()
	if v.focus != nil {
		v.holder.Add(v.focus.node)
		v.focus.measureHead()
		v.focus.refocusComposer()
	}
	layer.Remove()
	v.fitDialog()
}

func (v *View) setChromeHidden(on bool) {
	for _, n := range []*caution.PanelNode{v.header, v.uiBar, v.rule, v.shell} {
		n.Hidden(on)
	}
	v.area.Hidden(on)
}

func (v *View) focusHolder() *caution.PanelNode {
	if v.hypr.on {
		return v.hypr.layer
	}
	return v.holder
}
