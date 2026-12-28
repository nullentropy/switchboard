package main

import (
	"fmt"
	"slices"
	"strings"

	caution "github.com/nullentropy/caution"
)

type railRow struct {
	node, bg     *caution.PanelNode
	title, agent *caution.LabelNode
	line         *caution.RichTextNode
	icon         *stateMark
	op           *opSlot
	flags        *flagRow
	lineThinking thinkingLabel
	lineSent     sentSpans
}

func (v *View) buildShell() {
	v.railList = caution.VStack().Gap(2).Pad(8).Align("stretch").
		Anchor(caution.A{Left: px(0), Right: px(0), Top: px(0)})
	v.rows = map[*Agent]*railRow{}
	v.holder = caution.Panel().Anchor(fill())
	v.sideW = sidebarWidth(float64(v.set.SidebarW))
	split := caution.HSplit().Anchor(fill()).
		Pos(v.sideW).Min(sidebarMin, mainMin)
	split.OnResize(func(pos float64) { v.resizeSidebar(split, pos) })
	v.shell = caution.Panel().Bg("$panelAlt").Anchor(fill()).Kids(
		caution.Glass().Anchor(fill()).OnPick(func(_, _ float64, _ caution.Node) {}),
		split.Kids(
			caution.Panel().Bg("$panelAlt").Kids(
				caution.Scroll().NoFade().Anchor(fill()).Kids(v.railList),
			),
			caution.Panel().Kids(
				v.holder,
				caution.Panel().Bg("$edgeSoft").Anchor(caution.A{Left: px(0), Top: px(0), Bottom: px(0)}).Width(1),
			),
		),
	)
}

const (
	sidebarDefault = 264.0
	sidebarMin     = 200.0
	sidebarMax     = 480.0
	mainMin        = 420.0
)

func (v *View) focusW() float64 {
	if v.s == nil {
		return 0
	}
	w, _ := v.s.Viewport()
	if w <= 0 || v.hypr.on {
		return w
	}
	return w - splitGap - splitFirst(w, v.sideW, sidebarMin, mainMin)
}

func sidebarWidth(w float64) float64 {
	if w <= 0 {
		return sidebarDefault
	}
	return min(max(w, sidebarMin), sidebarMax)
}

func (v *View) resizeSidebar(split *caution.SplitNode, pos float64) {
	w := sidebarWidth(pos)
	if w != pos {
		split.Pos(w)
	}
	v.sideW = w
	go v.hub.UpdateSettings(func(s *Settings) { s.SidebarW = int(w) })
	if v.focus != nil {
		v.focus.measureHead()
	}
}

func (v *View) layoutRail() {
	if v.focus == nil {
		return
	}
	d := v.hub.Dispatcher
	pieces := map[string]caution.Node{}
	piece := func(key string, build func() caution.Node) caution.Node {
		n := v.railPieces[key]
		if n == nil {
			n = build()
		}
		pieces[key] = n
		return n
	}
	gap := func(key string, h float64) caution.Node {
		return piece(fmt.Sprint("gap ", key, h), func() caution.Node { return caution.Panel().Height(h) })
	}
	var kids []caution.Node
	if v.rows[d] == nil {
		v.rows[d] = v.newRow(d)
	}
	kids = append(kids, v.rows[d].node)
	kids = append(kids, gap("dispatcher", 6))
	if f := v.filterRow(&v.railFilt, true); f != nil {
		kids = append(kids, f)
		kids = append(kids, gap("projects", 4))
	}
	if text := v.railFilterText(); text != "" {
		kids = append(kids, piece("filter "+text, func() caution.Node { return v.railFilter(text) }))
		kids = append(kids, gap("filter", 4))
	}
	list, head := v.railOrder()
	var scripted map[*Agent]caution.Node
	if v.uiSlot("railRow") != nil {
		scripted = map[*Agent]caution.Node{}
		data, first := v.uiNow(), ""
		for _, a := range list {
			out, err := v.uiRenderSession("railRow", data, a)
			if err != nil {
				if first == "" {
					first = err.Error()
				}
				continue
			}
			scripted[a] = out
		}
		if first != "" {
			kids = append(kids, piece("notice "+v.ui.name+" "+first, func() caution.Node { return uiNotice(v.ui.name, "railRow", first) }))
			kids = append(kids, gap("notice", 4))
		}
	}
	keys := make([]sessionKey, len(list))
	for i, a := range list {
		keys[i] = v.sessionKey(a)
	}
	heads := railHeads(keys, head)
	for i, a := range list {
		if h := heads[i]; h.section != "" {
			kids = append(kids, piece("section "+h.section, func() caution.Node {
				return caution.Panel().Height(30).NoFade().Kids(
					caution.Label(strings.ToUpper(h.section)).FontSize(10).Weight(650).Color("$inkFaint").
						Anchor(caution.A{Left: px(12), Right: px(12), Bottom: px(2)}))
			}))
		}
		if h := heads[i]; h.project != "" {
			hh := map[bool]float64{true: 22, false: 30}[h.section != ""]
			kids = append(kids, piece(fmt.Sprint("project ", railSection(keys[i].group), " ", hh, " ", h.project), func() caution.Node {
				return caution.Panel().Height(hh).NoFade().Kids(
					caution.HStack().Gap(6).Align("center").Anchor(caution.A{Left: px(12), Right: px(12), Bottom: px(4)}).Kids(
						icon(icFolder, 12, "$inkFaint"),
						caution.Label(h.project).FontSize(11).Weight(650).Color("$inkFaint").Grow(1),
					))
			}))
		}
		if n := scripted[a]; n != nil {
			kids = append(kids, n)
			continue
		}
		r := v.rows[a]
		if r == nil {
			r = v.newRow(a)
			v.rows[a] = r
		}
		kids = append(kids, r.node)
	}
	v.railPieces = pieces
	setKids(v.railList, kids)
	v.updateRow(d, d.Status())
	for _, a := range list {
		if t := v.tiles[a]; t != nil && scripted[a] == nil {
			v.updateRow(a, t.snap)
		}
	}
}

func (v *View) railOrder() ([]*Agent, bool) {
	list := orderSessions(v.display(), v.sessionKey, true)
	projects := map[string]bool{}
	for _, a := range list {
		projects[projectOf(v.tiles[a].snap.Meta)] = true
	}
	return list, len(projects) > 1
}

type railHead struct {
	section, project string
}

var railSections = []string{"Needs you", "Working", "Done", "Ended"}

func railHeads(keys []sessionKey, byProject bool) []railHead {
	sections := map[int]bool{}
	for _, k := range keys {
		sections[railSection(k.group)] = true
	}
	out := make([]railHead, len(keys))
	cur, curProject := -1, ""
	for i, k := range keys {
		s := railSection(k.group)
		if s != cur && len(sections) > 1 {
			out[i].section = railSections[s]
		}
		if byProject && (s != cur || k.project != curProject) {
			out[i].project = k.project
		}
		cur, curProject = s, k.project
	}
	return out
}

func (v *View) newRow(a *Agent) *railRow {
	r := &railRow{
		icon:  newMark(v.set, v.later(), "", 14, "$inkDim"),
		title: caution.Label("").FontSize(13).Weight(600).Grow(1),
		agent: icon("", 12, "$inkFaint"),
		line:  previewText(nil, v.openLink).FontSize(12).Color("$inkDim"),
		op:    newOpSlot(11, 12),
		flags: newFlagRow(),
	}
	r.lineThinking.n = r.line
	r.bg = caution.Panel().Radius(8).Anchor(fill())
	r.node = caution.Panel().Height(52).NoFade().Kids(
		r.bg,
		caution.Glass().HoverFill("$hover").Anchor(fill()).
			OnPick(func(_, _ float64, _ caution.Node) { v.switchTo(a) }),
		caution.HStack().Gap(8).Align("center").Anchor(caution.A{Left: px(12), Right: px(12), Top: px(9)}).
			Kids(r.icon.box, r.title, r.op.box, r.agent, r.flags.box),
		r.line.Anchor(caution.A{Left: px(34), Right: px(12), Top: px(30)}),
	)
	if a != v.hub.Dispatcher {
		r.node.Context(v.sessionMenu(a)...)
	}
	return r
}

func (r *railRow) showAgent(v *View, a *Agent, s Status) {
	glyph, ink := sessionGlyph(v.set, s.Meta, "$inkFaint")
	if a == v.hub.Dispatcher {
		glyph, ink = icSparkles, "$inkFaint"
	}
	if s.Unseen {
		ink = "$accent"
	}
	r.agent.SetText(glyph).Color(ink)
}

func (v *View) updateRow(a *Agent, s Status) {
	r := v.rows[a]
	if r == nil || v.focus == nil {
		return
	}
	r.icon.set(v.set, stateIcon(s.State), "$"+stateToken(s.State))
	title := s.Meta.Title
	if s.Meta.Cloud != nil {
		title = "cloud: " + title
	}
	r.title.SetText(strings.Join(strings.Fields(title), " "))
	r.op.show(v, s.Meta.Operator)
	r.showAgent(v, a, s)
	r.flags.set(v.hub.scripts.badgesFor(a))
	status, color := statusSpans(s)
	shown := collapseSpans(status)
	r.lineSent.set(r.line, shown).Color(color)
	r.lineThinking.set(v.set, spanText(shown), 12, false, thinking(s))
	if a == v.focus.a {
		r.bg.Bg("$userBg")
	} else {
		r.bg.Bg("$panelAlt")
	}
}

func (v *View) switchTo(a *Agent) {
	if v.focus != nil && v.focus.a == a {
		return
	}
	if a != v.hub.Dispatcher {
		v.selectSession(a)
	}
	v.openFocus(a)
}

func (v *View) step(d int) {
	if v.focus != nil && v.focus.chg != nil && v.focus.chg.isOpen() {
		v.focus.chg.step(d)
		return
	}
	if v.focus == nil {
		v.move(d)
		return
	}
	list, _ := v.railOrder()
	next := railStep(v.hub.Dispatcher, list, v.focus.a, d)
	if next == nil {
		return
	}
	if next != v.hub.Dispatcher {
		v.selectSession(next)
	}
	v.showFocus(next)
}

func railStep(disp *Agent, sessions []*Agent, cur *Agent, d int) *Agent {
	list := append([]*Agent{disp}, sessions...)
	for i, a := range list {
		if a == cur {
			return list[(i+d+len(list))%len(list)]
		}
	}
	return nil
}

func afterRemoval(disp *Agent, sessions []*Agent, removed *Agent) *Agent {
	i := slices.Index(sessions, removed)
	switch {
	case i >= 0 && i+1 < len(sessions):
		return sessions[i+1]
	case i > 0:
		return sessions[i-1]
	}
	return disp
}

func (v *View) railFilterText() string {
	var parts []string
	if v.goal != "" {
		parts = append(parts, "Goal: "+v.goal)
	}
	if v.hostOnly != "" {
		parts = append(parts, "Host: "+v.hostOnly)
	}
	if o, ok := v.set.operator(v.opOnly); ok && v.opOnly != "" {
		parts = append(parts, "Operator: "+o.Name)
	}
	return strings.Join(parts, ", ")
}

func (v *View) railFilter(text string) *caution.PanelNode {
	return caution.Panel().Height(40).Bg("$panel").Radius(8).NoFade().Kids(
		caution.HStack().Gap(8).Align("center").Anchor(caution.A{Left: px(12), Right: px(8), CenterY: px(0)}).Kids(
			icon(icLayers, 12, "$inkFaint"),
			caution.Label(text).FontSize(12).Color("$inkDim").Grow(1).Tip(text),
			caution.Button("Show all").Tip("Clear the filter and list every session").OnClick(v.clearFilter),
		))
}

func (v *View) clearFilter() {
	v.goal, v.project, v.hostOnly, v.opOnly = "", "", "", ""
	v.layoutWall()
}
