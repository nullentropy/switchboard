package main

import (
	"math"
	"time"

	caution "github.com/nullentropy/caution"
)

const (
	headLeft   = 58.0
	headEdge   = 14.0
	headClear  = 16.0
	headRowGap = 9.0
	headEndGap = 8.0
)

func propW(n caution.Node) float64 {
	w, _ := n.Prop("width").(float64)
	return w
}

func propH(n caution.Node) float64 {
	h, _ := n.Prop("height").(float64)
	return h
}

func stackGap(n *caution.StackNode) float64 {
	if g, ok := n.Prop("gap").(float64); ok {
		return g
	}
	return 8
}

func stackW(n *caution.StackNode) float64 {
	kids := kidsOf(n)
	w := stackGap(n) * float64(max(0, len(kids)-1))
	for _, k := range kids {
		w += propW(k)
	}
	return w
}

func labelW(s string, size float64, weight int) float64 {
	if s == "" {
		return 0
	}
	return math.Ceil(drawnW(s, size, caution.TextOpts{Weight: weight})) + 1
}

func fitHeadRow(avail, lead, title, op, chip, status, trail float64) (showChip, showStatus bool, titleW float64) {
	need := func(c, s bool) float64 {
		w := lead + headRowGap + title + op
		if c && chip > 0 {
			w += headRowGap + chip
		}
		if s && status > 0 {
			w += headRowGap + status
		}
		if trail > 0 {
			w += headRowGap + trail
		}
		return w
	}
	switch {
	case need(true, true) <= avail:
		return true, true, title
	case need(true, false) <= avail:
		return true, false, title
	}
	return false, false, min(title, max(0, title-(need(false, false)-avail)))
}

func (f *focusView) fitHead() {
	if f == nil || f.head.row == nil || f.head.ends == nil {
		return
	}
	clear := headEdge + stackW(f.head.ends) + headClear
	left := headLeft + f.head.lead
	if at := [2]float64{f.head.lead, clear}; at != f.head.placed {
		f.head.placed = at
		f.head.node.Anchor(caution.A{Left: px(left), Right: px(clear), CenterY: px(0)})
		f.head.back.Anchor(caution.A{Left: px(headEdge + f.head.lead), CenterY: px(0)})
	}
	if f.head.topW <= 0 {
		f.head.topW = f.v.focusW()
	}
	avail := math.Inf(1)
	if f.head.topW > 0 {
		avail = f.head.topW - left - clear
	}
	setKid(f.head.top, f.head.back, f.head.topW <= 0 || f.head.topW-clear >= headEdge+f.head.lead+propW(f.head.back.Kid(0))+headEndGap)
	title := labelW(f.head.titleText, 15, 650)
	status := 0.0
	if f.head.stateText != "" {
		status = labelW(f.head.stateText, 12, 550) + 4
	}
	fit := func(fs []tileFlag) (bool, bool, float64) {
		return fitHeadRow(avail, propW(f.head.icon.box), title, stackGap(f.head.titleRow)+stackW(f.op.box), propW(f.picks.agent), status, flagsW(fs))
	}
	flags := f.flagList
	chip, stat, tw := fit(flags)
	if bare := bareFlags(flags); (!stat || tw < title) && flagsW(bare) < flagsW(flags) {
		flags = bare
		chip, stat, tw = fit(flags)
	}
	f.flags.set(flags)
	f.head.title.Width(tw)
	f.head.stateBox.Width(status)
	kids := []caution.Node{f.head.icon.box, f.head.titleRow}
	if chip {
		kids = append(kids, f.picks.agent)
	}
	if stat && status > 0 {
		kids = append(kids, f.head.stateBox)
	}
	if f.flags.w > 0 {
		kids = append(kids, f.flags.box)
	}
	setKids(f.head.row, kids)
}

func (f *focusView) measureHead() {
	if f.head.top == nil {
		return
	}
	if w := f.v.focusW(); w > 0 && w != f.head.guess {
		f.head.guess, f.head.topW = w, w
		f.fitHead()
	}
	f.head.top.Bounds(func(_, _, w, _ float64) {
		if f.v.focus != f || w == f.head.topW && w > 0 {
			return
		}
		f.head.topW = w
		f.fitHead()
		if later := f.v.later(); later != nil {
			later(100*time.Millisecond, f.measureHead)
		}
	})
}
