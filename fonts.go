package main

import (
	"cmp"
	"fmt"
	"math"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"

	caution "github.com/nullentropy/caution"

	"switchboard/platform"
)

const (
	uiFontDefault   = "Inter"
	codeFontDefault = "JetBrains Mono"
	uiSizeDefault   = 13
	codeSizeDefault = 12
	minFontSize     = 9
	maxFontSize     = 20
	fontListH       = 220.0
)

var (
	bundledFonts = []string{uiFontDefault, codeFontDefault, "Lucide"}
	zoomSteps    = []float64{0.5, 0.67, 0.75, 0.8, 0.9, 1, 1.1, 1.25, 1.5, 1.75, 2}
)

type textLookKey struct {
	ui, code         string
	uiSize, codeSize int
	zoom             float64
}

func textLook(s Settings) textLookKey {
	return textLookKey{s.UIFont, s.CodeFont, fontSize(s.UIFontSize, uiSizeDefault), fontSize(s.CodeFontSize, codeSizeDefault), zoomOf(s)}
}

func fontSize(n, def int) int {
	if n == 0 {
		return def
	}
	return min(max(n, minFontSize), maxFontSize)
}

func zoomOf(s Settings) float64 {
	if s.Zoom <= 0 {
		return 1
	}
	return s.Zoom
}

func nextZoom(cur float64, dir int) float64 {
	switch {
	case dir > 0:
		if i := slices.IndexFunc(zoomSteps, func(z float64) bool { return z > cur+0.001 }); i >= 0 {
			return zoomSteps[i]
		}
		return zoomSteps[len(zoomSteps)-1]
	case dir < 0:
		for _, z := range slices.Backward(zoomSteps) {
			if z < cur-0.001 {
				return z
			}
		}
		return zoomSteps[0]
	}
	return 1
}

func (v *View) zoomBy(dir int) {
	z := nextZoom(zoomOf(v.set), dir)
	v.hub.UpdateSettings(func(s *Settings) {
		s.Zoom = z
		if z == 1 {
			s.Zoom = 0
		}
	})
}

func textScales(set Settings) (ui, mono float64) {
	ui = float64(fontSize(set.UIFontSize, uiSizeDefault)) / uiSizeDefault
	code := float64(fontSize(set.CodeFontSize, codeSizeDefault)) / codeSizeDefault
	return ui, code / ui
}

type shownText struct {
	ui, code           string
	uiScale, monoScale float64
}

var shownFonts atomic.Pointer[shownText]

func currentText() shownText {
	if t := shownFonts.Load(); t != nil {
		return *t
	}
	return shownText{uiFontDefault, codeFontDefault, 1, 1}
}

var installed struct {
	pathsOnce sync.Once
	paths     map[string][]string
	listOnce  sync.Once
	ui, code  []string
}

func installedPaths() map[string][]string {
	installed.pathsOnce.Do(func() {
		installed.paths = map[string][]string{}
		for _, f := range platform.InstalledFonts() {
			if !slices.Contains(installed.paths[f.Family], f.Path) {
				installed.paths[f.Family] = append(installed.paths[f.Family], f.Path)
			}
		}
	})
	return installed.paths
}

func fontChoices(code bool) []string {
	installed.listOnce.Do(func() {
		fams := caution.InstalledFonts()
		for _, f := range platform.InstalledFonts() {
			fams = append(fams, caution.InstalledFont{Family: f.Family, Mono: f.Mono})
		}
		installed.ui, installed.code = fontLists(fams)
	})
	if code {
		return installed.code
	}
	return installed.ui
}

func fontLists(fams []caution.InstalledFont) (ui, code []string) {
	mono := map[string]bool{}
	for _, f := range fams {
		if f.Family == "" || strings.HasPrefix(f.Family, ".") || slices.Contains(bundledFonts, f.Family) {
			continue
		}
		if _, ok := mono[f.Family]; !ok {
			ui = append(ui, f.Family)
		}
		mono[f.Family] = mono[f.Family] || f.Mono
	}
	byName := func(a, b string) int { return cmp.Compare(strings.ToLower(a), strings.ToLower(b)) }
	slices.SortFunc(ui, byName)
	for _, f := range ui {
		if mono[f] {
			code = append(code, f)
		}
	}
	return append([]string{uiFontDefault}, ui...), append([]string{codeFontDefault}, code...)
}

func useFont(s *caution.Session, family, fallback string) string {
	if family == "" || family == fallback {
		return fallback
	}
	var err error
	if paths := installedPaths()[family]; len(paths) > 0 {
		err = s.AddFontFile(family, paths...)
	} else {
		err = s.AddInstalledFont(family)
	}
	if err != nil {
		return fallback
	}
	return family
}

func (v *View) applyFonts(set Settings) {
	ui, code := useFont(v.s, set.UIFont, uiFontDefault), useFont(v.s, set.CodeFont, codeFontDefault)
	v.s.SetFonts(ui, code, uiFontDefault, codeFontDefault)
	uiScale, monoScale := textScales(set)
	v.s.SetTextScale(uiScale, monoScale)
	v.s.SetZoom(zoomOf(set))
	shownFonts.Store(&shownText{ui, code, uiScale, uiScale * monoScale})
}

func (p *settingsPane) fonts() {
	p.section("Fonts", "")
	p.fontPicker("Interface font", "Used for everything but code.", false,
		func(s Settings) string { return s.UIFont }, func(s *Settings, f string) { s.UIFont = f })
	p.sizePicker("Interface text size", uiSizeDefault,
		func(s Settings) int { return s.UIFontSize }, func(s *Settings, n int) { s.UIFontSize = n })
	p.fontPicker("Code font", "Used for code and diffs.", true,
		func(s Settings) string { return s.CodeFont }, func(s *Settings, f string) { s.CodeFont = f })
	p.sizePicker("Code text size", codeSizeDefault,
		func(s Settings) int { return s.CodeFontSize }, func(s *Settings, n int) { s.CodeFontSize = n })

	p.section("Zoom", "")
	var labels []string
	for _, z := range zoomSteps {
		labels = append(labels, fmt.Sprintf("%d%%", int(math.Round(z*100))))
	}
	at := func(set Settings) int {
		z := zoomOf(set)
		best := 0
		for i, s := range zoomSteps {
			if math.Abs(s-z) < math.Abs(zoomSteps[best]-z) {
				best = i
			}
		}
		return best
	}
	v := p.s.v
	sel := caution.Select(labels, at(p.set)).OnSelect(func(i int) {
		v.hub.UpdateSettings(func(s *Settings) {
			s.Zoom = zoomSteps[i]
			if s.Zoom == 1 {
				s.Zoom = 0
			}
		})
	})
	p.syncs = append(p.syncs, func(set Settings) { syncSelected(sel, at(set)) })
	p.row("Zoom", "Scales the whole window.", sel)
}

func (p *settingsPane) sizePicker(title string, def int, get func(Settings) int, put func(*Settings, int)) {
	v := p.s.v
	var labels []string
	for n := minFontSize; n <= maxFontSize; n++ {
		labels = append(labels, strconv.Itoa(n))
	}
	at := func(set Settings) int { return fontSize(get(set), def) - minFontSize }
	sel := caution.Select(labels, at(p.set)).OnSelect(func(i int) {
		n := minFontSize + i
		if n == def {
			n = 0
		}
		v.hub.UpdateSettings(func(s *Settings) { put(s, n) })
	})
	p.syncs = append(p.syncs, func(set Settings) { syncSelected(sel, at(set)) })
	p.row(title, "", sel)
}

func (p *settingsPane) fontPicker(title, desc string, code bool, get func(Settings) string, put func(*Settings, string)) {
	v := p.s.v
	def := uiFontDefault
	if code {
		def = codeFontDefault
	}
	shown := func(set Settings) string { return cmp.Or(get(set), def) }
	btn := caution.Button(shown(p.set))
	box := caution.VStack().Gap(8).Align("stretch")
	list := caution.VStack().Gap(2).Align("stretch").NoFade().Anchor(caution.A{Left: px(0), Right: px(0), Top: px(0)})
	var names []string
	query := ""
	render := func() {
		var kids []caution.Node
		q := strings.ToLower(strings.TrimSpace(query))
		cur := shown(v.set)
		for i, name := range names {
			if q != "" && !strings.Contains(strings.ToLower(name), q) {
				continue
			}
			pick := ""
			if i > 0 {
				pick = name
			}
			mark := caution.Node(caution.Panel().Width(14))
			if name == cur {
				mark = icon(icCheck, 14, "$accent")
			}
			kids = append(kids, caution.Panel().Height(30).Radius(6).NoFade().Kids(
				caution.Glass().HoverFill("$hover").Anchor(fill()).OnPick(func(_, _ float64, _ caution.Node) {
					v.hub.UpdateSettings(func(s *Settings) { put(s, pick) })
				}),
				caution.HStack().Gap(10).Align("center").Anchor(caution.A{Left: px(10), Right: px(10), Top: px(0), Bottom: px(0)}).Kids(
					mark, caution.Label(name).FontSize(13).Clips().Grow(1)),
			))
		}
		if len(kids) == 0 {
			kids = append(kids, caution.Label("No fonts match.").FontSize(12).Color("$inkFaint"))
		}
		setKids(list, kids)
	}
	open := false
	toggle := func() {
		open = !open
		if !open {
			setKids(box, nil)
			return
		}
		field := caution.TextField("").Placeholder("Search fonts")
		field.OnInput(func(s string) { query = s; render() })
		query = ""
		setKids(box, []caution.Node{field,
			caution.Panel().Height(fontListH).Radius(8).Bg("$panel").Kids(
				caution.Scroll().Anchor(caution.A{Left: px(4), Right: px(4), Top: px(4), Bottom: px(4)}).Kids(list))})
		setKids(list, []caution.Node{caution.Label("Loading fonts.").FontSize(12).Color("$inkFaint")})
		go func() {
			got := fontChoices(code)
			v.s.Update(func() {
				names = got
				render()
			})
		}()
		field.Focus()
	}
	btn.OnClick(toggle)
	p.syncs = append(p.syncs, func(set Settings) {
		btn.SetLabel(shown(set))
		if open {
			toggle()
		}
	})
	p.row(title, desc, btn)
	p.body.Add(box)
}

func (v *View) refitText() {
	for _, t := range v.tiles {
		t.agentKey = ""
		t.update(t.snap)
	}
	v.layoutWall()
}
