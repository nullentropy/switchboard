package main

import (
	"time"

	caution "github.com/nullentropy/caution"
)

const (
	toastFor  = 4 * time.Second
	toastMaxW = 420.0
	toastPadX = 14.0
	toastLine = 18.0
	toastGap  = 8.0
)

func (v *View) toast(text string) {
	lines := wrapLines(text, 13, toastMaxW-2*toastPadX)
	w := toastMaxW
	if len(lines) == 1 {
		w = min(toastMaxW, textW(lines[0], 13, false)*1.05+2*toastPadX)
	}
	var n *caution.Node
	gone := func() {
		if n.Parent() == v.toastBox {
			n.Remove()
		}
	}
	n = caution.Panel().W(w).H(float64(len(lines))*toastLine+20).Bg("$panel").Radius(8).Border("$edge", 1).
		Shadow(18, 0, 6, "#00000040").FadeIn(150*time.Millisecond).Kids(
		caution.Label(text).FontSize(13).Color("$ink").Wrap().Anchor(caution.A{Left: px(toastPadX), Right: px(toastPadX), Top: px(10)}),
		caution.Glass().Anchor(fill()).OnPick(func(_, _ float64, _ *caution.Node) { gone() }))
	head, _ := v.header.Prop("height").(float64)
	bar, _ := v.uiBar.Prop("height").(float64)
	v.toastBox.Anchor(caution.A{Right: px(headerPadR), Top: px(head + bar + 1 + toastGap)})
	v.toastBox.Add(n)
	if later := v.later(); later != nil {
		later(toastFor, gone)
	}
}
