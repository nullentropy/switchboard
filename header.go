package main

import (
	"math"
	"strings"

	caution "github.com/nullentropy/caution"
)

const (
	headerPadL   = 20
	headerPadR   = 16
	headerGap    = 24
	brandIconW   = 18
	brandGap     = 9
	statsLeft    = 210
	statW        = 88
	statGap      = 12
	rightGap     = 8
	limitsGap    = 24
	controlPadX  = 12
	appName      = "Switchboard"
	interSpaceEm = 0.33
)

func brandMark() *caution.PanelNode {
	const gap = 1.5
	t := (brandIconW - gap) / 2
	tile := func(x, y float64, bg string) *caution.PanelNode {
		return caution.Panel().Width(t).Height(t).Radius(2).Bg(bg).Anchor(caution.A{Left: px(x), Top: px(y)})
	}
	dark := tile(t+gap, t+gap, "$edge").Kids(
		caution.Panel().Width(5).Height(1).Radius(0.5).Bg("$accent").Anchor(caution.A{Left: px(1.5), Top: px(3)}),
		caution.Panel().Width(3).Height(1).Radius(0.5).Bg("$inkFaint").Anchor(caution.A{Left: px(1.5), Top: px(5)}),
	)
	return caution.Panel().Width(brandIconW).Height(brandIconW).Kids(
		tile(0, 0, "$accent"), tile(t+gap, 0, "$stNeed"), tile(0, t+gap, "$stReady"), dark)
}

type headerLayout struct {
	width, inset           float64
	slim                   bool
	titleW, bigW, compactW float64
	limitsW                float64
	updateW, chipW         float64
	cleanW                 float64
}

type headerShow struct {
	bigStats, stats, brand, title bool
	limits, update                bool
	chip, clean                   bool
}

func (l headerLayout) fit() headerShow {
	s := headerShow{bigStats: !l.slim, stats: true, brand: true, title: true,
		limits: l.limitsW > 0, update: true, clean: l.cleanW > 0}
	keepChip := true
	drops := []func(){
		func() { s.bigStats = false },
		func() { s.limits = false },
		func() { s.clean = false },
		func() { s.title = false },
		func() { s.update = false },
		func() { s.stats = false },
		func() { keepChip = false },
		func() { s.brand = false },
	}
	for _, drop := range drops {
		s.chip = keepChip && l.folded(s)
		if l.fits(s) {
			break
		}
		drop()
	}
	s.chip = keepChip && l.folded(s)
	return s
}

func (l headerLayout) folded(s headerShow) bool {
	return !s.limits && l.limitsW > 0
}

func (l headerLayout) fits(s headerShow) bool {
	return l.leftEnd(s)+headerGap <= l.width-headerPadR-l.rightW(s)
}

func (l headerLayout) brandEnd(s headerShow) float64 {
	if !s.brand {
		return l.inset
	}
	end := l.inset + headerPadL + brandIconW
	if s.title {
		end += brandGap + l.titleW
	}
	if s.update && l.updateW > 0 {
		end += brandGap + l.updateW
	}
	return end
}

func (l headerLayout) statsX(s headerShow) float64 {
	return statsAt(l.inset, s.title, l.brandEnd(s))
}

func statsAt(inset float64, title bool, brandEnd float64) float64 {
	if title {
		return max(inset+statsLeft, brandEnd+headerGap)
	}
	return brandEnd + headerGap
}

func (l headerLayout) leftEnd(s headerShow) float64 {
	if !s.stats {
		return l.brandEnd(s)
	}
	if s.bigStats {
		return l.statsX(s) + l.bigW
	}
	return l.statsX(s) + l.compactW
}

func (l headerLayout) rightW(s headerShow) float64 {
	ws := []float64{newBtnW}
	if s.limits {
		ws = append(ws, l.limitsW)
	}
	if s.chip {
		ws = append(ws, l.chipW)
	}
	if s.clean {
		ws = append(ws, l.cleanW)
	}
	w := float64(len(ws)-1) * rightGap
	for _, x := range ws {
		w += x
	}
	return w
}

const newBtnW = cleanIconW

func newSessionButton(open func()) *caution.PanelNode {
	return caution.Panel().Width(newBtnW).Height(newBtnW).Radius(7).Bg("$accent").Kids(
		icon(icPlus, 14, "#ffffff").Anchor(caution.A{CenterX: px(0), CenterY: px(0)}),
		caution.Glass().HoverFill("#ffffff1a").Anchor(fill()).Tip(strings.TrimSpace("New session "+keyLabel("new"))).OnPick(func(_, _ float64, _ caution.Node) { open() }),
	)
}

func (v *View) buildUpdateButton() {
	v.update.mark = newMark(v.set, nil, icUpdateReady, updateIconSize, "$accent")
	v.update.mark.box.Anchor(caution.A{Left: px(updatePadL), CenterY: px(0)})
	v.update.ver = caution.Label("").FontSize(updateTextSize).Weight(600).Color("$accent").Anchor(caution.A{Left: px(updateTextX), CenterY: px(0)})
	v.update.pick = caution.Glass().HoverFill("$hover").Anchor(fill()).OnPick(func(_, _ float64, _ caution.Node) { v.restartToUpdate() })
	v.update.btn = caution.Panel().Width(cleanIconW).Height(cleanIconW).Radius(7).Bg("$panelAlt").Border("$edgeSoft", 1).Kids(v.update.mark.box, v.update.ver, v.update.pick)
}

const (
	updateIconSize = 14
	updateTextSize = 12
	updatePadL     = 5
	updatePadR     = 10
	updateTextX    = updatePadL + updateIconSize + 2
)

func updateButtonW(version string) float64 {
	return math.Ceil(updateTextX + drawnW(version, updateTextSize, caution.TextOpts{Weight: 600}) + updatePadR)
}

func buttonW(label string) float64 { return textW(label, 13, false) + 2*controlPadX }

func spacedTextW(s string, size float64) float64 {
	return textW(strings.ReplaceAll(s, " ", ""), size, false) + float64(strings.Count(s, " "))*size*interSpaceEm
}

func (v *View) headerLayout(width float64) headerLayout {
	bigW := float64(3*statW + 2*statGap)
	if v.spentW > 0 {
		bigW += statGap + max(statW, v.spentW)
	}
	l := headerLayout{width: width, inset: v.titleInset(), slim: v.slim,
		titleW: textW(appName, 15, false), bigW: bigW, compactW: v.compactW,
		limitsW: v.limits.width}
	if v.update.tip != "" {
		l.updateW = v.update.w
	}
	l.chipW = v.limits.chipW
	if v.clean.ready || v.clean.busy {
		l.cleanW = cleanIconW
	}
	return l
}

func (v *View) fitHeader() {
	if v.header != nil && v.s != nil && !v.uiHeadOn {
		v.measureChip()
		w, _ := v.s.Viewport()
		v.showHeader(v.headerLayout(w).fit())
	}
	v.placeHeader()
	if v.focus != nil {
		v.focus.measureHead()
	}
	v.fitDialog()
}

func (v *View) showHeader(s headerShow) {
	setKid(v.header, v.headBrand, s.brand)
	brand := []caution.Node{v.headMark}
	if s.title {
		brand = append(brand, v.headTitle)
	}
	if s.update && v.update.tip != "" {
		brand = append(brand, v.update.btn)
	}
	setKids(v.headBrand, brand)
	setKid(v.header, v.statsRow, s.stats && s.bigStats)
	setKid(v.header, v.compact, s.stats && !s.bigStats)
	if s.limits {
		setKids(v.limits.box, v.limits.cols)
	} else {
		setKids(v.limits.box, nil)
	}
	var right []caution.Node
	if s.limits {
		right = append(right, v.limits.box)
	}
	if s.chip {
		right = append(right, v.drawChip())
	}
	if s.clean {
		right = append(right, v.clean.btn)
	}
	setKids(v.headRight, append(right, v.newBtn))
}

func setKid(parent nodeHolder, n caution.Node, on bool) {
	switch {
	case on && n.Parent() != parent:
		parent.Add(n)
	case !on && n.Parent() == parent:
		n.Remove()
	}
}
