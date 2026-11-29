package main

import (
	"slices"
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
	projSelW     = 170
	appName      = "Switchboard"
	interSpaceEm = 0.33
	newShortText = "New"
)

type headerLayout struct {
	width, inset           float64
	slim                   bool
	titleW, bigW, compactW float64
	limitWs                []float64
	projW, updateW         float64
	newLongW, newShortW    float64
}

type headerShow struct {
	bigStats, stats, brand, title bool
	limits                        int
	projects, update, longNew     bool
}

func (l headerLayout) fit() headerShow {
	s := headerShow{bigStats: !l.slim, stats: true, brand: true, title: true,
		limits: len(l.limitWs), projects: true, update: true, longNew: true}
	drops := []func(){func() { s.bigStats = false }}
	for range l.limitWs {
		drops = append(drops, func() { s.limits-- })
	}
	drops = append(drops,
		func() { s.projects = false },
		func() { s.title = false },
		func() { s.longNew = false },
		func() { s.update = false },
		func() { s.stats = false },
		func() { s.brand = false },
	)
	for _, drop := range drops {
		if l.fits(s) {
			break
		}
		drop()
	}
	return s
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
	return end
}

func (l headerLayout) statsX(s headerShow) float64 {
	if s.title {
		return l.inset + statsLeft
	}
	return l.brandEnd(s) + headerGap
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
	ws := []float64{l.newShortW}
	if s.longNew {
		ws[0] = l.newLongW
	}
	if s.projects && l.projW > 0 {
		ws = append(ws, l.projW)
	}
	if s.limits > 0 {
		w := float64(s.limits-1) * limitsGap
		for _, g := range l.limitWs[:s.limits] {
			w += g
		}
		ws = append(ws, w)
	}
	if s.update && l.updateW > 0 {
		ws = append(ws, l.updateW)
	}
	w := float64(len(ws)-1) * rightGap
	for _, x := range ws {
		w += x
	}
	return w
}

func buttonW(label string) float64 { return textW(label, 13, false) + 2*controlPadX }

func spacedTextW(s string, size float64) float64 {
	return textW(strings.ReplaceAll(s, " ", ""), size, false) + float64(strings.Count(s, " "))*size*interSpaceEm
}

func (v *View) headerLayout(width float64) headerLayout {
	l := headerLayout{width: width, inset: v.titleInset(), slim: v.slim,
		titleW: textW(appName, 15, false), bigW: 3*(statW+statGap) + max(statW, v.spentW), compactW: v.compactW,
		limitWs: v.limitWs, newLongW: buttonW(v.newLong), newShortW: buttonW(newShortText)}
	if v.projSel != nil {
		l.projW = projSelW
	}
	if v.updateLabel != "" {
		l.updateW = buttonW(v.updateLabel)
	}
	return l
}

func (v *View) fitHeader() {
	if v.header != nil && v.s != nil && !v.uiHeadOn {
		w, _ := v.s.Viewport()
		v.showHeader(v.headerLayout(w).fit())
	}
	v.placeHeader()
}

func (v *View) showHeader(s headerShow) {
	setKid(v.header, v.headBrand, s.brand)
	setKid(v.headBrand, v.headTitle, s.title)
	setKid(v.header, v.statsRow, s.stats && s.bigStats)
	setKid(v.header, v.compact, s.stats && !s.bigStats)
	setKids(v.limitsBox, v.limitGroups[:s.limits])
	label := newShortText
	if s.longNew {
		label = v.newLong
	}
	if v.newBtn.Prop("label") != label {
		v.newBtn.SetLabel(label)
	}
	var right []*caution.Node
	if s.update && v.updateLabel != "" {
		right = append(right, v.updateBox)
	}
	if s.limits > 0 {
		right = append(right, v.limitsBox)
	}
	if s.projects && v.projSel != nil {
		right = append(right, v.projBox)
	}
	setKids(v.headRight, append(right, v.newBtn))
}

func setKid(parent, n *caution.Node, on bool) {
	switch {
	case on && n.Parent() != parent:
		parent.Add(n)
	case !on && n.Parent() == parent:
		n.Remove()
	}
}

func setKids(parent *caution.Node, kids []*caution.Node) {
	if !slices.Equal(parent.Children(), kids) {
		parent.Clear()
		parent.Kids(kids...)
	}
}
