package main

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"net"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"time"

	caution "github.com/nullentropy/caution"

	"switchboard/platform"
)

var px = caution.Px

func fill() caution.A { return caution.A{Left: px(0), Right: px(0), Top: px(0), Bottom: px(0)} }

const boardParkH = 100000

func park(in *caution.Node) *caution.Node {
	return caution.Panel().Anchor(caution.A{Left: px(0), Right: px(0), Top: px(0)}).H(0).Clips().
		Kids(in.Anchor(caution.A{Left: px(0), Right: px(0)}))
}

const (
	tileW    = 380.0
	tileH    = 138.0
	wallPad  = 24.0
	gap      = 14.0
	consoleH = 56.0
	dMsgMax  = 2
	dMsgLine = 17.0
	dMsgPad  = 9.0
	dMsgLeft = 50.0
)

type cueKind int

const (
	cueNeedsYou cueKind = iota
	cueDone
)

type View struct {
	s   *caution.Session
	hub *Hub

	root, body, wall, empty    *caution.Node
	area, field                *caution.Node
	boardStack, boardPark      *caution.Node
	goals                      *caution.Node
	goalChips                  map[string]*goalChip
	goalLines                  []*caution.Node
	briefs                     *caution.Node
	briefKey                   string
	notesSlot, goalsSlot       boardSlot
	sections                   []*section
	stats                      map[string]*caution.Node
	console                    *caution.Node
	dDot, dLine, dActions, cmd *caution.Node
	dMsg, dPick                *caution.Node
	dText                      string
	dSpans                     []caution.Span
	dWidth, dMsgH              float64
	cmdTray                    *tray
	tiles                      map[*Agent]*tile
	order, shown               []*Agent
	sel                        *Agent
	native                     bool
	header, statsRow, compact  *caution.Node
	spentStat                  *caution.Node
	goal                       string
	doneFilter                 bool
	doneScreen, doneList       *caution.Node
	focus                      *focusView
	shell, holder, railList    *caution.Node
	project                    string
	hostOnly                   string
	projNames                  []string
	projBox, projSel           *caution.Node
	opOnly, opSelKey           string
	opBox, opSel               *caution.Node
	opMenus                    bool
	barPick                    *barPicker
	limitsBox                  *caution.Node
	updateBox                  *caution.Node
	upd                        updateRun
	rows                       map[*Agent]*railRow
	dialog                     *caution.Node
	settings                   *settingsView
	askSend                    func()
	barKey                     string
	cols                       int
	set                        Settings
	dPend                      string
	dState0                    State
	lastPick                   time.Time
	lastPickX, lastPickY       float64
	ui                         *uiMount
	uiCur                      map[string]any
	uiLimits                   map[string]Limits
	uiBar, uiPark, rule        *caution.Node
	headBrand, headRight       *caution.Node
	emptyGo                    *caution.Node
	emptyAgents                *caution.Node
	uiHeadOn                   bool
	uiHead                     *caution.Node
	fullscreen                 bool
	slim                       bool
	terms                      map[*Agent]*sessionTerm
	termSize                   float64
	termLook                   string
	termMenu                   bool
	winTitle                   string
	headTitle, newBtn          *caution.Node
	cleanBtn, cleanPick        *caution.Node
	toastBox                   *caution.Node
	cleanIcon                  *stateMark
	cleanable, cleanBusy       bool
	look                       themeLook
	lookSet                    Settings
	backdrop, overlay          *caution.Node
	clean                      cleanPlan
	cleanKey                   string
	cleanAt                    time.Time
	cleaning                   bool
	recapping                  bool
	recapKey                   string
	recapList                  []goalRecap
	recapPop                   *caution.Node
	recapGoal                  string
	recapChip                  *caution.Node
	updateLabel                string
	limitGroups                []*caution.Node
	limitDrawn                 map[string]*limitGroup
	chipW                      float64
	chip                       *caution.Node
	chipKey                    chipKey
	limitWs                    []float64
	spentW, compactW           float64
	idle                       idleFX
	recapSeen                  map[string]bool
}

func mountView(hub *Hub, native bool) func(s *caution.Session) *caution.Node {
	return func(s *caution.Session) *caution.Node {
		v := &View{s: s, hub: hub, tiles: map[*Agent]*tile{}, set: hub.Settings(), dState0: -1, native: native}
		if native {
			platform.SetDockIcon(appIcon)
		}
		root := v.build()
		hub.attach(v)
		platform.ReportStarted()
		go s.Update(func() { caretToEnd(v.cmd) })
		if list := hub.takeInterrupted(); len(list) > 0 {
			v.confirmResume(list)
		}
		if msg := hub.takeLaunchUpdateFailure(); msg != "" {
			v.updateDialog("Could not update", msg+".")
		}
		go func() {
			t := time.NewTicker(time.Second)
			defer t.Stop()
			for {
				select {
				case <-s.Done():
					hub.detach(v)
					if v.focus != nil {
						v.focus.web.stop()
					}
					return
				case <-t.C:
					s.Update(v.tick)
				}
			}
		}()
		return root
	}
}

func (v *View) later() func(time.Duration, func()) {
	if v.s == nil {
		return nil
	}
	return func(d time.Duration, fn func()) { time.AfterFunc(d, func() { v.s.Update(fn) }) }
}

func (v *View) stat(key, label string) *caution.Node {
	n := caution.Label("0").FontSize(22).Weight(650)
	v.stats[key] = n
	pick := func() {
		v.closeFocus()
		for _, s := range v.sections {
			if s.key == key && s.node.Parent() != nil {
				s.node.Reveal()
			}
		}
		if key == "need" {
			v.nextWaiting()
		}
	}
	return caution.Panel().W(statW).H(46).Kids(
		caution.VStack().Gap(0).Anchor(caution.A{Left: px(0), CenterY: px(0)}).Kids(n, caution.Label(label).FontSize(11).Color("$inkFaint")),
		caution.Glass().Anchor(fill()).OnPick(func(_, _ float64, _ *caution.Node) { pick() }),
	)
}

func (v *View) menus() []caution.Menu {
	if m := v.termMenus(); m != nil {
		return m
	}
	return []caution.Menu{
		{Title: "Switchboard", App: true, Items: []caution.MenuItem{
			{Title: "Check for Updates…", OnPick: v.checkForUpdates},
			{Title: "Settings…", Key: platform.ModKey + "+,", OnPick: v.openSettings},
		}},
		{Title: "File", Items: []caution.MenuItem{
			{Title: "New Session…", Key: platform.ModKey + "+n", OnPick: v.openNew},
		}},
		{Title: "Session", Items: []caution.MenuItem{
			{Title: "Write a Message", Key: platform.ModKey + "+l", OnPick: v.focusInput},
			{Title: "Next Session That Needs You", Key: platform.ModKey + "+j", OnPick: v.nextWaiting},
		}},
		{Title: "View", Items: []caution.MenuItem{
			{Title: "Commands…", Key: platform.ModKey + "+k", OnPick: v.openPalette},
			{Title: "All Sessions", Key: platform.ModKey + "+0", OnPick: v.closeFocus},
		}},
		{Title: "Help", Items: []caution.MenuItem{
			{Title: "Keyboard Shortcuts", OnPick: v.openShortcuts},
		}},
	}
}

func (v *View) build() *caution.Node {
	s := v.s
	v.winTitle = "Switchboard"
	s.SetTitle(v.winTitle)
	s.SetTheme(themeTokens(v.set, v.set.Theme))
	s.SetMetrics(caution.MetricsCompact)
	s.PreloadSounds(soundNeed)
	s.AddFont("Inter", interURI)
	s.AddFont("JetBrains Mono", monoURI)
	s.AddFont("Lucide", iconURI)
	s.SetFonts("Inter", "JetBrains Mono")

	if runtime.GOOS != "linux" {
		s.SetMenu(v.menus()...)
	}
	v.bindKeys()

	v.stats = map[string]*caution.Node{}
	v.projBox = caution.HStack()
	v.opBox = caution.HStack()
	v.opMenus = len(v.set.Operators) > 0
	v.limitsBox = caution.HStack().Gap(limitsGap).Align("center")
	v.updateBox = caution.HStack().Align("center")
	v.drawUpdate()
	v.drawLimits()
	v.compact = caution.RichText().FontSize(12).Color("$inkDim")
	v.spentStat = v.stat("spent", "Spent")
	v.statsRow = caution.HStack().Gap(statGap).Align("center").Kids(
		v.stat("need", stateWords["need"]), v.stat("work", stateWords["work"]), v.stat("done", stateWords["done"]), v.spentStat,
	)
	v.headTitle = caution.Label(appName).FontSize(15).Weight(650)
	v.headBrand = caution.HStack().Gap(brandGap).Align("center").Kids(brandMark(), v.headTitle)
	v.newBtn = newSessionButton(v.openNew)
	v.buildClean()
	v.headRight = caution.HStack().Gap(rightGap).Align("center").Anchor(caution.A{Right: px(headerPadR), CenterY: px(0)})
	s.OnFullscreen(v.setFullscreen)
	v.uiPark = caution.Panel()
	v.header = caution.Panel().Dock("top").H(v.headerH(false)).Bg("$titlebar").WindowDrag().Kids(park(v.uiPark), v.headBrand, v.headRight)
	v.fitHeader()
	v.rule = caution.Panel().Dock("top").H(1).Bg("$edgeSoft")
	v.uiBar = caution.Panel().Dock("top").H(0).Bg("$bg")
	v.loadUI()

	v.cols = colsFor(s.Viewport())
	v.boardPark = caution.Panel().H(boardParkH)
	v.wall = caution.Scroll().Anchor(fill()).Kids(v.buildBoard(), park(v.boardPark))
	v.emptyGo = v.buildEmpty()
	v.empty = v.emptyGo

	floor := caution.Glass().Anchor(fill()).OnPick(func(x, y float64, _ *caution.Node) {
		now := time.Now()
		near := abs(x-v.lastPickX) < 8 && abs(y-v.lastPickY) < 8
		if near && now.Sub(v.lastPick) < 450*time.Millisecond {
			v.lastPick = time.Time{}
			v.openNew()
			return
		}
		v.lastPick, v.lastPickX, v.lastPickY = now, x, y
	})
	v.field = caution.Panel().Kids(floor, v.wall)

	v.console = v.buildConsole()
	v.cmdTray = newTray(v, "$titlebar")
	v.restoreBarDraft()
	v.area = caution.DockPanel().Anchor(fill()).Kids(v.console, v.barPick.panel, v.cmdTray.box, v.dMsg, v.field)
	s.OnFileDrop(v.dropFiles)
	v.backdrop = caution.Panel().Anchor(fill())
	v.overlay = caution.Panel().Anchor(fill())
	v.body = caution.Panel().Bg("$bg").Kids(v.backdrop, v.area)
	v.applyLook(v.set)

	for _, a := range v.hub.Agents() {
		v.addTile(a)
	}
	v.layoutBoard()
	v.syncEmpty()
	v.refreshSummary()
	v.updateDispatcher(v.hub.Dispatcher.Snapshot())

	s.OnResize(func(w, h float64) {
		v.fitHeader()
		if v.settings != nil {
			v.settings.fit()
		}
		v.fitConsole(w, h)
		if len(v.goals.Children()) > 0 {
			v.layoutGoals()
		}
		if c := colsFor(w, h); c != v.cols {
			v.cols = c
			for _, sec := range v.sections {
				switch {
				case sec.inbox:
				case miniGroup(sec.key):
					sec.body.SetProp("columns", caution.Grid(gridCols(c+1)).Prop("columns"))
				default:
					sec.body.SetProp("columns", caution.Grid(gridCols(c)).Prop("columns"))
				}
			}
		}
	})

	v.root = caution.DockPanel().Anchor(fill()).Kids(v.header, v.uiBar, v.rule, v.body)
	v.refreshUI()
	v.watchIdle()
	if l := v.hub.takeLink(); l != nil {
		v.showLink(*l)
	}
	v.toastBox = caution.VStack().Gap(toastGap).Align("end")
	return caution.Panel().Kids(v.root, v.overlay, v.toastBox)
}

func (v *View) titleInset() float64 {
	if v.native && !v.fullscreen {
		return 72
	}
	return 0
}

func (v *View) setFullscreen(on bool) {
	v.fullscreen = on
	v.fitHeader()
}

func (v *View) placeHeader() {
	inset := v.titleInset()
	statsX := inset + statsLeft
	if v.headTitle != nil && v.headTitle.Parent() == nil {
		statsX = inset + headerPadL + brandIconW + headerGap
	}
	v.headBrand.Anchor(caution.A{Left: px(headerPadL + inset), CenterY: px(0)})
	v.statsRow.Anchor(caution.A{Left: px(statsX), CenterY: px(0)})
	v.compact.Anchor(caution.A{Left: px(statsX), CenterY: px(0)})
	if v.uiHead != nil {
		v.uiHead.Anchor(caution.A{Left: px(inset), Right: px(0), Top: px(0), Bottom: px(0)})
	}
}

func (v *View) headerH(compact bool) float64 {
	switch {
	case v.native:
		return 66
	case compact:
		return 44
	}
	return 60
}

func clip(s string, n int) string {
	s = strings.Join(strings.Fields(s), " ")
	if r := []rune(s); len(r) > n {
		return string(r[:max(n-1, 1)]) + "…"
	}
	return s
}

func abs(x float64) float64 {
	if x < 0 {
		return -x
	}
	return x
}

func (v *View) buildConsole() *caution.Node {
	d := v.hub.Dispatcher
	v.dDot = caution.Panel().W(8).H(8).Radius(4).Anchor(caution.A{Left: px(20), Top: px(dMsgPad + (dMsgLine-8)/2)})
	v.dLine = linkText(nil, v.openLink).ClickThrough().FontSize(12).Color("$inkDim").Anchor(caution.A{Left: px(dMsgLeft), Right: px(16), Top: px(dMsgPad)})
	v.dPick = caution.Glass().HoverFill("$hover").Anchor(fill()).Tip("Open the dispatcher conversation").OnPick(func(_, _ float64, _ *caution.Node) { v.openFocus(d) })
	v.dMsg = caution.Panel().Dock("bottom").H(0).Bg("$titlebar").Clips().Kids(
		caution.Panel().H(1).Bg("$edgeSoft").Anchor(caution.A{Left: px(0), Right: px(0), Top: px(0)}),
		v.dDot, v.dPick, v.dLine)
	v.dActions = caution.HStack().Gap(6).Align("center")
	if v.s != nil {
		v.fitConsole(v.s.Viewport())
	}
	v.cmd = caution.Textarea("").Rows(1).EnterSends().Placeholder("Ask the dispatcher to start, steer or report on sessions, or to run a goal as a swarm")
	v.cmd.OnInput(func(s string) {
		v.barPick.input(s)
		v.keepBarDraft()
	})
	v.cmd.OnSubmit(v.submitBar)
	v.barPick = newBarPicker(v)
	return caution.Panel().Dock("bottom").H(consoleH).Bg("$titlebar").Clips().Kids(
		caution.Panel().H(1).Bg("$edgeSoft").Anchor(caution.A{Left: px(0), Right: px(0), Top: px(0)}),
		caution.HStack().Gap(10).Align("center").Anchor(caution.A{Left: px(16), Right: px(16), CenterY: px(0)}).Kids(
			icon(icSparkles, 16, "$accent"), v.cmd.Fill(1), kbd(platform.ModLabel+"L"), v.dActions,
			caution.Button("Send").Primary().OnClick(func() {
				v.submitBar(valueOf(v.cmd))
				v.cmd.Focus()
			})),
	)
}

func shortcutsHint(open func()) *caution.Node {
	return caution.Panel().W(textW("Shortcuts", 11, false)+kbdW("?")+22).H(24).Radius(6).Kids(
		caution.HStack().Gap(5).Align("center").Anchor(caution.A{Left: px(6), CenterY: px(0)}).Kids(
			kbd("?"), caution.Label("Shortcuts").FontSize(11).Color("$inkFaint")),
		caution.Glass().HoverFill("$hover").Anchor(fill()).Tip("Every keyboard shortcut").
			OnPick(func(_, _ float64, _ *caution.Node) { open() }),
	)
}

func (v *View) submitBar(text string) {
	if strings.TrimSpace(text) == "" && len(v.cmdTray.imgs) == 0 {
		return
	}
	if strings.TrimSpace(text) == "/cleanup" {
		v.cmd.ClearValue()
		v.keepBarDraft()
		v.cleanUp()
		return
	}
	if v.barPick.open(text) && v.barPick.tab(false, text, -1) {
		return
	}
	v.cmd.ClearValue()
	v.barPick.show(nil)
	imgs := v.cmdTray.take()
	v.keepBarDraft()
	go v.hub.Dispatcher.SendImages(v.routeOperator(text), imgs)
}

func (v *View) keepBarDraft() {
	v.hub.SetBarDraft(Draft{Text: valueOf(v.cmd), Images: v.cmdTray.imgs})
}

func caretToEnd(n *caution.Node) {
	if t := valueOf(n); t != "" {
		n.SetValueNow(t)
	}
}

func (v *View) restoreBarDraft() {
	d := v.hub.BarDraft()
	v.cmd.SetValue(d.Text)
	v.cmdTray.imgs = d.Images
	v.cmdTray.draw()
	v.cmdTray.onChange = v.keepBarDraft
}

func (v *View) fitConsole(w, _ float64) {
	v.dWidth = w - dMsgLeft - 16
	v.drawDispatcherLine()
}

func (v *View) drawDispatcherLine() {
	lines := dispatcherLines(v.dText, v.dWidth)
	v.dMsgH = 2*dMsgPad + float64(len(lines))*dMsgLine
	v.dLine.SetSpans(reflowSpans(v.dSpans, strings.Join(lines, "\n"))...)
	v.dMsg.H(v.dMsgH)
}

func dispatcherLines(text string, width float64) []string {
	lines := wrapLines(text, 12, width)
	if len(lines) > dMsgMax {
		lines = lines[:dMsgMax]
		last := lines[dMsgMax-1]
		lines[dMsgMax-1] = clip(last, len([]rune(last))-1)
	}
	return lines
}

func (v *View) focusInput() {
	if v.focus == nil {
		v.focusCommand()
		return
	}
	v.closeDialog()
	v.focus.composer.Focus()
}

func (v *View) focusCommand() {
	if v.focus != nil && v.focus.a == v.hub.Dispatcher {
		v.closeDialog()
		v.focus.composer.Focus()
		return
	}
	v.closeFocus()
	v.closeDialog()
	v.cmd.Focus()
}

func (v *View) updateDispatcher(s Snapshot) {
	tok := "$" + stateToken(s.State)
	v.dDot.Bg(tok)
	line, color := "Dispatcher is idle", "$inkFaint"
	var reply []caution.Span
	for i := len(s.Entries) - 1; i >= 0; i-- {
		e := s.Entries[i]
		if e.Kind == EntryAssistant {
			reply = markdownSpans(e.Text)
			line, color = spanText(reply), "$inkDim"
			break
		}
		if e.Kind == EntryWidget {
			line, color = "Dispatcher shows a "+e.Widget.Kind, "$inkDim"
			if e.Widget.Title != "" {
				line += ": " + e.Widget.Title
			}
			break
		}
		if e.Kind == EntryUser {
			break
		}
	}
	if s.State == Working || s.State == Starting {
		line, color = "Dispatcher: "+strings.TrimPrefix(s.Activity, "mcp__switchboard__"), "$inkDim"
	} else if len(v.hub.agentsHere()) == 0 {
		line, color = noAgentText(), "$stNeed"
	}
	if len(s.Pending) > 0 {
		p := s.Pending[0]
		line, color = strings.TrimSpace("Dispatcher wants "+p.Tool+" "+p.Summary), "$stNeed"
	}
	if reply == nil || spanText(reply) != line {
		reply = plainSpans(line)
	}
	if n := len(s.Queued); n > 0 {
		reply = append(plainSpans(fmt.Sprintf("%d pending  ·  ", n)), reply...)
	}
	v.dSpans = collapseSpans(reply)
	v.dText = spanText(v.dSpans)
	v.dLine.SetColor(color)
	v.drawDispatcherLine()

	key := ""
	if len(s.Pending) > 0 {
		key = s.Pending[0].ReqID
	}
	if key != v.dPend || s.State != v.dState0 {
		v.dPend, v.dState0 = key, s.State
		v.dActions.Clear()
		d := v.hub.Dispatcher
		if key != "" {
			p := s.Pending[0]
			v.dActions.Kids(
				caution.Button("Deny").OnClick(func() { d.Answer(p.ReqID, false, false, nil) }),
				caution.Button("Allow").Primary().OnClick(func() { d.Answer(p.ReqID, true, false, nil) }),
			)
		}
		if s.State == Working || s.State == Starting {
			v.dActions.Add(caution.Button("Interrupt").Tip("Interrupt the dispatcher").OnClick(d.Interrupt))
		}
	}
}

func (v *View) play(src string) {
	if v.set.Sounds {
		v.s.Play(src)
	}
}

func colsFor(w, _ float64) int {
	c := int((w - 2*wallPad + gap) / (tileW + gap))
	return max(1, min(c, 6))
}

func gridCols(n int) []caution.GridCol {
	cols := make([]caution.GridCol, n)
	for i := range cols {
		cols[i] = caution.GridCol{Weight: 1, Align: "stretch"}
	}
	return cols
}

func (v *View) syncEmpty() {
	if len(v.order) == 0 && v.empty.Parent() == nil {
		v.wall.Remove()
		v.field.Add(v.empty)
	} else if len(v.order) > 0 && v.empty.Parent() != nil {
		v.empty.Remove()
		v.field.Add(v.wall)
	}
}

func (v *View) addTile(a *Agent) {
	t := newTile(v, a)
	v.tiles[a] = t
	v.order = append(v.order, a)
	t.update(a.Snapshot())
}

func (v *View) agentAdded(a *Agent) {
	v.s.Update(func() {
		if v.tiles[a] == nil {
			v.addTile(a)
			v.layoutBoard()
			v.syncEmpty()
			v.refreshSummary()
		}
		v.refreshUI()
	})
}

func (v *View) agentRemoved(a *Agent) {
	v.s.Update(func() {
		v.dropTerm(a)
		if v.removeTile(a) {
			v.syncEmpty()
			v.refreshSummary()
		}
		v.refreshUI()
	})
}

func (v *View) removeTile(a *Agent) bool {
	if v.tiles[a] == nil {
		return false
	}
	var next *Agent
	if v.focus != nil && v.focus.a == a {
		list, _ := v.railOrder()
		next = afterRemoval(v.hub.Dispatcher, list, a)
	}
	delete(v.tiles, a)
	for i, x := range v.order {
		if x == a {
			v.order = append(v.order[:i:i], v.order[i+1:]...)
			break
		}
	}
	if v.sel == a {
		v.sel = nil
	}
	v.layoutBoard()
	if next != nil {
		v.switchTo(next)
	}
	return true
}

func (v *View) agentChanged(a *Agent) {
	snap := a.Snapshot()
	v.s.Update(func() {
		if a == v.hub.Dispatcher {
			v.updateDispatcher(snap)
		}
		v.updateTile(a, snap)
		if v.focus != nil {
			v.updateRow(a, snap)
			if v.focus.a == a {
				v.focus.update(snap)
			}
		}
		v.refreshSummary()
		v.refreshUI()
		v.syncIdle()
	})
}

func (v *View) updateTile(a *Agent, snap Snapshot) {
	t := v.tiles[a]
	if t == nil {
		return
	}
	was, card := groupOf(t.state), t.card
	state, title, goal := t.state, t.snap.Meta.Title, t.snap.Meta.Goal
	t.update(snap)
	if groupOf(t.state) != was || t.card != card ||
		(goal != "" || snap.Meta.Goal != "") && (t.state != state || snap.Meta.Title != title || snap.Meta.Goal != goal) {
		v.layoutBoard()
		if v.sel == a {
			t.setSelected(true)
		}
	}
}

func (v *View) cue(_ *Agent, k cueKind) {
	if k != cueNeedsYou {
		return
	}
	v.s.Update(func() { v.play(soundNeed); v.refreshUI() })
}

func (v *View) settingsChanged() {
	set := v.hub.Settings()
	v.s.Update(func() {
		themeChanged := set.Theme != v.set.Theme || !maps.Equal(themeTokens(set, set.Theme), themeTokens(v.set, set.Theme))
		v.set = set
		v.drawUpdate()
		v.syncOperatorUI()
		v.syncMenuBar()
		if themeChanged {
			v.applyTheme(set)
		}
		if v.settings != nil {
			v.settings.refresh(set)
		}
		if v.loadUI() {
			v.applyUI()
		} else {
			v.refreshUI()
		}
		v.syncIdle()
	})
}

func (v *View) applyTheme(set Settings) {
	v.s.SetTheme(themeTokens(set, set.Theme))
	v.applyLook(set)
	for _, t := range v.tiles {
		t.restyle()
		t.needLook()
		t.statusFX.retint(set)
		t.icon.retint(set)
		t.miniIcon.retint(set)
	}
	for _, r := range v.rows {
		r.lineFX.retint(set)
		r.icon.retint(set)
	}
	if v.cleanIcon != nil {
		v.cleanIcon.retint(set)
	}
	if f := v.focus; f != nil {
		f.restyle()
		f.activityFX.retint(set)
		f.icon.retint(set)
		for _, sh := range f.shown {
			if sh.mark != nil {
				sh.mark.retint(set)
			}
		}
	}
	v.retintIdle()
}

func (v *View) refreshSummary() {
	count := v.showTotals()
	v.checkCleanup(false)
	v.checkRecaps()
	v.winTitle = windowTitle(count["need"])
	v.s.SetTitle(v.winTitle)
	v.syncMenuBar()
	v.syncProjects()
	v.syncOperators()
	v.fitHeader()
}

func windowTitle(need int) string {
	if need == 0 {
		return "Switchboard"
	}
	return fmt.Sprintf("Switchboard (%s: %d)", stateWords["need"], need)
}

const countGap = "     "

func compactCounts(count map[string]int) []caution.Span {
	var spans []caution.Span
	for _, c := range []struct{ k, tok string }{{"need", "stNeed"}, {"work", "stWork"}, {"done", "stReady"}} {
		if count[c.k] == 0 {
			continue
		}
		if len(spans) > 0 {
			spans = append(spans, caution.Span{Text: countGap})
		}
		spans = append(spans, caution.Span{Text: "● ", Color: "$" + c.tok}, caution.Span{Text: fmt.Sprintf("%s %d", stateWords[c.k], count[c.k])})
	}
	return spans
}

func (v *View) showTotals() map[string]int {
	count := map[string]int{}
	var cost spend
	for _, a := range v.order {
		if t := v.tiles[a]; t != nil {
			count[groupOf(t.state)]++
			cost.add(t.snap)
		}
	}
	for _, k := range []string{"need", "work", "done"} {
		c := "$ink"
		if count[k] == 0 {
			c = "$inkFaint"
		} else if k == "need" {
			c = "$stNeed"
		}
		v.stats[k].SetText(fmt.Sprint(count[k])).SetColor(c)
	}
	spent := cost.String()
	v.spentW = textW(spent, 22, false)
	v.stats["spent"].SetText(spent).SetColor(map[bool]string{true: "$ink", false: "$inkFaint"}[cost.known > 0])
	setKid(v.statsRow, v.spentStat, !cost.unknown())
	spans := compactCounts(count)
	if !cost.unknown() {
		if len(spans) > 0 {
			spans = append(spans, caution.Span{Text: countGap})
		}
		spans = append(spans, caution.Span{Text: spent, Color: "$inkFaint"})
	}
	v.compactW = 0
	for _, sp := range spans {
		v.compactW += spacedTextW(sp.Text, 12)
	}
	v.compact.SetSpans(spans...)
	return count
}

func (v *View) tick() {
	v.checkCleanup(true)
	for _, t := range v.tiles {
		t.tickClock()
	}
	if v.focus != nil {
		v.focus.tickClock()
	}
	if v.ui != nil && (v.limitsMoved() || v.ui.tick) {
		v.refreshUI()
	}
}

func (v *View) closeDialog() {
	v.askSend = nil
	if v.settings != nil {
		v.settings.close()
	}
	if v.dialog != nil {
		v.dialog.Remove()
		v.dialog = nil
	}
	v.syncIdle()
}

func (v *View) showDialog(d *caution.Node) {
	if v.dialog != nil {
		d.NoFade()
	}
	v.closeDialog()
	v.dialog = d.OnDismiss(v.closeDialog)
	v.body.Add(d)
	v.syncIdle()
}

var (
	modes      = []string{"default", "acceptEdits", "auto", "plan", "bypassPermissions"}
	modeLabels = []string{"Ask first", "Accept edits", "Auto", "Plan", "Bypass permissions"}
	modeHelp   = []string{
		"Asks before every edit and command.",
		"Edits files without asking and asks before commands.",
		"Claude decides what to ask about. Codex and Gemini treat this as Accept edits.",
		"Writes a plan for you to approve before it edits anything.",
		"Runs everything without asking.",
	}
)

const bypassWarning = "That includes deleting files and pushing code. Use it in a container or a throwaway checkout."

func indexOf(xs []string, x string) int {
	for i, y := range xs {
		if y == x {
			return i
		}
	}
	return 0
}

func (v *View) openNew() {
	set := v.hub.Settings()
	here := ""
	if v.focus != nil {
		if m := v.focus.a.Snapshot().Meta; m.Host == "" {
			here = sessionFolder(m)
		}
	}
	recent := v.hub.recentFolders(here)
	cwd := ""
	if len(recent) > 0 {
		cwd = recent[0]
	} else {
		cwd, _ = os.UserHomeDir()
	}
	model, effort, mode, provider := set.Model, set.Effort, set.Mode, set.Provider
	on, account := "", ""
	if mode == "" {
		mode = "default"
	}
	folder := caution.TextField(cwd).Placeholder("/path/to/repo")
	prompt := caution.Textarea("").Placeholder("What should it do? The first line names the session (optional)").Rows(5).EnterSends()
	errL := caution.Label("").FontSize(12).Color("$stFail")
	for _, f := range []*caution.Node{folder, prompt} {
		f.OnInput(func(string) {})
	}
	relayout, refillAccounts := func() {}, func() {}
	hasEffort, agentCount, accountCount := true, 2, 1
	effortBox := caution.Panel().H(32)
	pickEffort := func() {
		effortBox.Clear()
		opts := v.hub.efforts(provider, model)
		hasEffort = opts != nil
		relayout()
		if opts == nil {
			effort = ""
			return
		}
		if !slices.Contains(opts, effort) {
			effort = ""
		}
		names := append([]string{"Default"}, opts...)
		effortBox.Add(caution.Select(names, max(0, slices.Index(names, effort))).OnSelect(func(i int) {
			effort = ""
			if i > 0 {
				effort = names[i]
			}
		}).Anchor(fill()))
	}
	modelBox := caution.Panel().H(32)
	pickModel := func() {
		modelsOn := on
		if on == cloudHost {
			modelsOn = ""
		}
		names := append([]string{"Default"}, v.hub.modelsOn(modelsOn, provider)...)
		if model != "" && indexOf(names, model) == 0 && names[0] != model {
			names = append(names, model)
		}
		sel := caution.Select(names, indexOf(names, model)).OnSelect(func(i int) {
			model = ""
			if i > 0 {
				model = names[i]
			}
			pickEffort()
		})
		modelBox.Clear()
		modelBox.Add(sel.Anchor(fill()))
		pickEffort()
	}
	pickModel()
	provBox := caution.Panel().H(32)
	agentLine := func(text string) {
		provBox.Clear()
		provBox.Add(caution.Label(text).FontSize(13).Color("$inkFaint").Anchor(caution.A{Left: px(0), CenterY: px(0)}))
	}
	fillAgents := func(agents []string) {
		if len(agents) == 0 {
			where := on
			if on == cloudHost {
				where = ""
			}
			agentCount = 2
			relayout()
			agentLine("No coding agent is installed on " + hostLabel(where))
			return
		}
		agentCount = len(agents)
		relayout()
		if !slices.Contains(agents, provider) {
			provider, model = agents[0], ""
			pickModel()
		}
		labels := make([]string, len(agents))
		for i, p := range agents {
			labels[i] = providerName(p)
		}
		provBox.Clear()
		provBox.Add(caution.Select(labels, indexOf(agents, provider)).OnSelect(func(i int) {
			if agents[i] != provider {
				model = ""
			}
			provider = agents[i]
			pickModel()
			refillAccounts()
		}).Anchor(fill()))
	}
	loadAgents := func() {
		if on == "" || on == cloudHost {
			fillAgents(v.hub.agentsHere())
			return
		}
		want, env := on, set.accountEnv(on, account)
		agentCount = 2
		relayout()
		agentLine("Checking " + want + "…")
		go func() {
			var agents []string
			for _, p := range providers {
				path, err := whichOn(want, env, p)
				if err != nil {
					agents = providers
					break
				}
				if path != "" {
					agents = append(agents, p)
				}
			}
			v.s.Update(func() {
				if on == want {
					fillAgents(agents)
				}
			})
		}()
	}
	loadAgents()
	modeNote := caution.Label(modeHelp[max(0, indexOf(modes, mode))]).FontSize(12).Color("$inkFaint").Wrap()
	modeH := 70.0
	modeSel := caution.Select(modeLabels, indexOf(modes, mode)).OnSelect(func(i int) {
		mode, modeH = modes[i], 70
		if mode == "bypassPermissions" {
			modeH = 104
			modeNote.SetText(modeHelp[i] + " " + bypassWarning).SetColor("$stFail")
		} else {
			modeNote.SetText(modeHelp[i]).SetColor("$inkFaint")
		}
		relayout()
	})
	modeBox := caution.VStack().Gap(4).Align("stretch").Kids(modeSel, modeNote)

	goalF := caution.TextField("").Placeholder("Optional: groups sessions working toward one thing")
	goalF.OnInput(func(string) {})
	wt := v.hub.RepoBusy("", expandHome(cwd))
	wtBox := caution.Checkbox("Separate worktree on a new branch", wt).OnToggle(func(b bool) {
		wt = b
		relayout()
	})
	base, hasBases := "", false
	baseBox := caution.Panel().H(32)
	var busy, bases busyCheck
	loadBases := func(dir string) {
		n := bases.gen.Add(1)
		base, hasBases = "", false
		relayout()
		if on == cloudHost {
			return
		}
		want := on
		go func() {
			b, err := opsOn(want).Bases(dir)
			v.s.Update(func() {
				if bases.gen.Load() != n || err != nil {
					return
				}
				first := "HEAD (default)"
				if b.Default != "" {
					first = b.Default + " (default)"
				}
				values := append(append([]string{""}, b.Local...), b.Remote...)
				labels := append([]string{first}, values[1:]...)
				baseBox.Clear()
				baseBox.Add(caution.Select(labels, 0).OnSelect(func(i int) { base = values[i] }).Anchor(fill()))
				hasBases = true
				relayout()
			})
		}()
	}
	pickFolder := func(s string) {
		switch on {
		case "":
			dir := expandHome(strings.TrimSpace(s))
			wt = v.hub.RepoBusy("", dir)
			wtBox.SetChecked(wt)
			loadBases(dir)
		case cloudHost:
			loadBases("")
		default:
			v.checkBusy(&busy, on, strings.TrimSpace(s), func(b bool) {
				wt = b
				wtBox.SetChecked(wt)
				relayout()
			})
			loadBases(strings.TrimSpace(s))
		}
	}
	folder.OnInput(pickFolder)
	folderBox := caution.Panel().H(32)
	folderRow := caution.HStack().Gap(8).Align("center").Kids(folderBox.Fill(1))
	fillFolders := func(recent []string) {
		folderBox.Clear()
		if len(recent) == 0 {
			folder.SetValue("")
			folderBox.Add(folder.Anchor(fill()))
			return
		}
		folder.SetValue(recent[0])
		names := make([]string, len(recent), len(recent)+1)
		for i, p := range recent {
			if on == cloudHost {
				names[i] = shortPath(p)
			} else {
				names[i] = shortPathOn(on, p)
			}
		}
		names = append(names, "Other…")
		folderBox.Add(caution.Select(names, 0).OnSelect(func(i int) {
			if i == len(recent) {
				folderBox.Clear()
				folderBox.Add(folder.Anchor(fill()))
				folder.Focus()
				return
			}
			folder.SetValue(recent[i])
			pickFolder(recent[i])
		}).Anchor(fill()))
	}
	fillFolders(recent)
	accountBox := caution.Panel().H(32)
	fillAccounts := func() {
		accountBox.Clear()
		account = ""
		names := []string{"Default"}
		for _, a := range set.accounts(cmpOr(on, "")) {
			names = append(names, a.Name)
		}
		if on == cloudHost {
			names = []string{"Default"}
			for _, a := range set.Accounts {
				names = append(names, a.Name)
			}
		}
		accountCount = len(names)
		relayout()
		labels, pick := slices.Clone(names), 0
		if on != cloudHost {
			rooms := v.hub.accountRooms(on, cmpOr(provider, "claude"))
			for i, r := range rooms {
				if i < len(labels) && r.room >= 0 {
					labels[i] += fmt.Sprintf("  (%.0f%% used)", 100-r.room)
				}
			}
			if best, ok := bestRoom(rooms); ok && best.room >= 0 {
				pick = max(0, indexOf(names, accountLabel(best.name)))
				if best.name != "" {
					account = best.name
				}
			}
		}
		accountBox.Add(caution.Select(labels, pick).OnSelect(func(i int) {
			account = ""
			if i > 0 {
				account = names[i]
			}
		}).Anchor(fill()))
	}
	fillAccounts()
	refillAccounts = fillAccounts
	hostNames, hostLabels := v.hub.newSessionHosts()
	var browse *caution.Node
	hostSel := caution.Select(hostLabels, 0).OnSelect(func(i int) {
		on = hostNames[i]
		if browse != nil {
			browse.Remove()
			if on == "" {
				folderRow.Add(browse)
			}
		}
		fillAccounts()
		pickModel()
		loadAgents()
		if on == "" {
			fillFolders(recent)
		} else {
			fillFolders(v.hub.recentFoldersOn(on))
		}
		pickFolder(valueOf(folder))
	})
	starting := false
	start := func() {
		if on != "" {
			v.startRemote(on, account, valueOf(folder), provider, model, effort, mode, strings.TrimSpace(valueOf(goalF)), valueOf(prompt), base, wt, errL, &starting)
			return
		}
		dir := expandHome(strings.TrimSpace(valueOf(folder)))
		if st, err := os.Stat(dir); err != nil || !st.IsDir() {
			errL.SetText("That folder does not exist.")
			return
		}
		if err := checkBin(v.hub, provider); err != nil {
			errL.SetText(err.Error())
			return
		}
		v.hub.UpdateSettings(func(s *Settings) { s.Model, s.Effort, s.Mode, s.Provider = model, effort, mode, provider })
		a, err := v.hub.New(Meta{Provider: provider, Title: titleFrom(valueOf(prompt), dir), Cwd: dir, Account: account, Model: model, Effort: effort, Mode: mode, Goal: strings.TrimSpace(valueOf(goalF)), Base: base}, wt)
		if err != nil {
			errL.SetText(err.Error())
			return
		}
		v.closeDialog()
		if p := strings.TrimSpace(valueOf(prompt)); p != "" {
			go a.Send(p)
		} else {
			v.openFocus(a)
		}
	}
	for _, f := range []*caution.Node{prompt, folder, goalF} {
		f.OnSubmit(func(string) { start() })
	}

	if platform.HasFileDialog {
		browse = caution.Button("Browse…").OnClick(func() {
			go func() {
				dir, err := platform.ChooseFolder("Choose a folder")
				if err != nil || dir == "" {
					return
				}
				v.s.Update(func() {
					folderBox.Clear()
					folderBox.Add(folder.Anchor(fill()))
					folder.SetValue(dir)
					pickFolder(dir)
				})
			}()
		})
		folderRow.Add(browse)
	}
	lbl := func(s string) *caution.Node { return caution.Label(s).FontSize(13).Color("$inkDim") }
	form := caution.Grid([]caution.GridCol{{Px: 90}, {Weight: 1, Align: "stretch"}}).ColGap(12).RowGap(10).
		Anchor(caution.A{Left: px(20), Right: px(20), Top: px(16)})
	d := caution.Dialog("New session")
	type formRow struct {
		label string
		box   *caution.Node
		h     *float64
		show  func() bool
	}
	always := func() bool { return true }
	field, check, text := 32.0, 20.0, 112.0
	rows := []formRow{
		{"Host", hostSel, &field, func() bool { return len(hostNames) > 1 }},
		{"Folder", folderRow, &field, always},
		{"Account", accountBox, &field, func() bool { return accountCount > 1 }},
		{"Agent", provBox, &field, func() bool { return agentCount > 1 }},
		{"Model", modelBox, &field, always},
		{"Effort", effortBox, &field, func() bool { return hasEffort }},
		{"Permissions", modeBox, &modeH, always},
		{"Goal", goalF, &field, always},
		{"Worktree", wtBox, &check, always},
		{"Base", baseBox, &field, func() bool { return wt && hasBases }},
		{"Prompt", prompt, &text, always},
	}
	shown := ""
	relayout = func() {
		var key strings.Builder
		for _, r := range rows {
			fmt.Fprint(&key, r.show(), *r.h)
		}
		if key.String() == shown {
			return
		}
		shown = key.String()
		form.Clear()
		h := 108.0
		for _, r := range rows {
			if r.show() {
				form.Add(lbl(r.label))
				form.Add(r.box)
				h += *r.h + 10
			}
		}
		d.CardSize(560, h)
	}
	relayout()
	loadBases(expandHome(strings.TrimSpace(valueOf(folder))))
	d.Kids(
		form,
		errL.Anchor(caution.A{Left: px(20), Bottom: px(26)}),
		caution.HStack().Gap(8).Anchor(caution.A{Right: px(20), Bottom: px(20)}).Kids(
			caution.Button("Cancel").OnClick(v.closeDialog),
			caution.Button("Start").Primary().Tip("Press Enter in any field to start. Shift+Enter adds a line to the prompt").OnClick(start),
		),
	)
	v.showDialog(d)
	prompt.Focus()
}

func (v *View) openRename(a *Agent) {
	field := caution.TextField(a.Snapshot().Meta.Title)
	save := func(s string) {
		if s = strings.TrimSpace(s); s != "" {
			v.hub.Rename(a, s)
		}
		v.closeDialog()
	}
	field.OnSubmit(save)
	d := caution.Dialog("Rename session").CardSize(420, 150).Kids(
		field.Anchor(caution.A{Left: px(20), Right: px(20), Top: px(16)}),
		caution.HStack().Gap(8).Anchor(caution.A{Right: px(20), Bottom: px(20)}).Kids(
			caution.Button("Cancel").OnClick(v.closeDialog),
			caution.Button("Rename").Primary().OnClick(func() { save(valueOf(field)) }),
		),
	)
	field.OnInput(func(string) {})
	v.showDialog(d)
	field.Focus()
}

func valueOf(n *caution.Node) string {
	s, _ := n.Prop("value").(string)
	return s
}

func expandHome(p string) string {
	if strings.HasPrefix(p, "~") {
		home, _ := os.UserHomeDir()
		p = home + p[1:]
	}
	return filepath.Clean(p)
}

func (v *View) updateChanged() {
	v.s.Update(func() {
		v.drawUpdate()
		v.refreshUI()
	})
}

func (v *View) drawUpdate() {
	v.updateBox.Clear()
	v.updateLabel = ""
	if tag := v.hub.UpdateReady(); tag != "" && v.hub.idleRestart.Load() {
		v.updateLabel = "Restarts when idle"
		v.updateBox.Add(caution.Button(v.updateLabel).Tip("Restarts into " + strings.TrimPrefix(tag, "v") + " once every session is idle").OnClick(v.restartToUpdate))
	} else if tag != "" {
		v.updateLabel = "Update " + strings.TrimPrefix(tag, "v") + " ready"
		v.updateBox.Add(caution.Button(v.updateLabel).Tip("Restart Switchboard into the new version").OnClick(v.restartToUpdate))
	}
	if v.header != nil {
		v.fitHeader()
	}
}

type updateRun struct {
	busy, inline, download bool
	title                  string
	pct                    float64
	tag                    string
	ready                  bool
	err                    error
	dlg, bar, pctLabel     *caution.Node
	box, ctl               *caution.Node
}

func (v *View) checkForUpdates()       { v.runUpdate(false, false) }
func (v *View) checkForUpdatesInline() { v.runUpdate(true, false) }
func (v *View) downloadUpdate()        { v.runUpdate(false, true) }
func (v *View) downloadUpdateInline()  { v.runUpdate(true, true) }

func (v *View) runUpdate(inline, download bool) {
	u := &v.upd
	u.inline = inline
	if !u.busy {
		u.busy, u.download, u.pct, u.tag, u.ready, u.err = true, download, -1, "", false, nil
		u.title = "Checking for updates…"
		if download {
			u.title = "Downloading the update…"
		}
		go func() {
			ctx, cancel := context.WithTimeout(context.Background(), 15*time.Minute)
			defer cancel()
			var tag string
			var ready bool
			var err error
			if download {
				tag, err = v.hub.DownloadUpdate(ctx)
				ready = err == nil
			} else {
				tag, ready, err = v.hub.CheckForUpdates(ctx)
			}
			v.s.Update(func() { v.finishUpdate(tag, ready, err) })
		}()
	}
	if inline {
		v.drawUpdateInline()
	} else {
		v.showUpdateDialog()
	}
}

func (v *View) updateProgress(tag string, got, total int64) {
	v.s.Update(func() {
		u := &v.upd
		if !u.busy {
			return
		}
		title := "Downloading " + strings.TrimPrefix(tag, "v") + "…"
		u.pct = -1
		if total > 0 {
			u.pct = float64(got) / float64(total)
		}
		switch {
		case u.inline:
			u.title = title
			v.drawUpdateInline()
		case v.dialog == nil || v.dialog != u.dlg:
			u.title = title
		case u.title != title || (u.pct >= 0) != (u.bar != nil):
			u.title = title
			v.showUpdateDialog()
		case u.bar != nil:
			u.bar.SetProp("value", u.pct)
			u.pctLabel.SetText(percent(u.pct))
		}
	})
}

func percent(f float64) string { return fmt.Sprintf("%d%%", int(f*100)) }

func (v *View) showUpdateDialog() {
	u := &v.upd
	u.bar, u.pctLabel = nil, nil
	d := caution.Dialog(u.title).CardSize(460, 130)
	if u.pct >= 0 {
		u.bar = caution.Progress(u.pct)
		u.pctLabel = caution.Label(percent(u.pct)).FontSize(13).Color("$inkDim")
		d.CardSize(460, 150).Add(caution.VStack().Gap(6).Align("stretch").
			Anchor(caution.A{Left: px(20), Right: px(20), Top: px(16)}).Kids(u.bar, u.pctLabel))
	}
	d.Add(caution.Button("Hide").Anchor(caution.A{Right: px(20), Bottom: px(20)}).OnClick(v.closeDialog))
	v.showDialog(d)
	u.dlg = d
}

func (v *View) finishUpdate(tag string, ready bool, err error) {
	u := &v.upd
	u.busy, u.tag, u.ready, u.err = false, tag, ready, err
	if u.inline {
		v.drawUpdateInline()
		return
	}
	if v.dialog == nil || v.dialog != u.dlg {
		return
	}
	have := "You have version " + strings.TrimPrefix(version, "v") + "."
	next := strings.TrimPrefix(tag, "v")
	switch {
	case err != nil && u.download:
		v.updateDialog("Could not download the update", plainUpdateErr(err))
	case err != nil:
		v.updateDialog("Could not check for updates", plainUpdateErr(err))
	case tag == "":
		v.updateDialog("Switchboard is up to date.", have)
	case ready:
		v.updateDialog("Switchboard "+next+" is ready", have+" Restart Switchboard to update.",
			caution.Button("Later").OnClick(v.closeDialog),
			caution.Button("Restart").Primary().OnClick(func() { v.confirmRestart(tag) }))
	default:
		v.updateDialog("Switchboard "+next+" is available", have+" Automatic updates are off.",
			caution.Button("Later").OnClick(v.closeDialog),
			caution.Button("Update").Primary().OnClick(v.downloadUpdate))
	}
}

func (v *View) updateInlineText() string {
	u := &v.upd
	next := strings.TrimPrefix(u.tag, "v")
	switch {
	case u.busy && u.pct >= 0:
		return u.title + " " + percent(u.pct)
	case u.busy:
		return u.title
	case u.err != nil && u.download:
		return "Could not download the update. " + plainUpdateErr(u.err)
	case u.err != nil:
		return "Could not check for updates. " + plainUpdateErr(u.err)
	case !u.inline:
		return ""
	case u.tag == "":
		return "Switchboard is up to date."
	case u.ready:
		return "Switchboard " + next + " is ready. Restart Switchboard to update."
	}
	return "Switchboard " + next + " is available. Automatic updates are off."
}

func (v *View) drawUpdateInline() {
	u := &v.upd
	if u.box == nil || u.ctl == nil {
		return
	}
	u.box.Clear()
	u.ctl.Clear()
	if !u.inline {
		u.ctl.Add(caution.Button("Check now").OnClick(v.checkForUpdatesInline))
		return
	}
	if s := v.updateInlineText(); s != "" {
		u.box.Add(caution.Label(s).FontSize(12).Color("$inkDim").Wrap())
	}
	if u.busy && u.pct >= 0 {
		u.box.Add(caution.Progress(u.pct).W(160))
	}
	switch {
	case u.busy || u.err != nil || u.tag == "":
	case u.ready:
		tag := u.tag
		u.ctl.Add(caution.Button("Restart").Primary().OnClick(func() { v.confirmRestart(tag) }))
	default:
		u.ctl.Add(caution.Button("Update").Primary().OnClick(v.downloadUpdateInline))
	}
	u.ctl.Add(caution.Button("Check now").OnClick(v.checkForUpdatesInline))
}

func plainUpdateErr(err error) string {
	var dns *net.DNSError
	var op *net.OpError
	switch {
	case errors.Is(err, context.DeadlineExceeded):
		return "It took too long. Try again later."
	case errors.As(err, &dns), errors.As(err, &op):
		return "Switchboard could not reach the release server. Check your internet connection."
	}
	return sentence(err)
}

func sentence(err error) string {
	s := err.Error()
	if s == "" {
		return s
	}
	return strings.ToUpper(s[:1]) + s[1:] + "."
}

func (v *View) updateDialog(title, body string, buttons ...*caution.Node) {
	if len(buttons) == 0 && body != "" {
		buttons = []*caution.Node{caution.Button("OK").Primary().OnClick(v.closeDialog)}
	}
	h := 110.0
	if body != "" {
		h = 170
	}
	d := caution.Dialog(title).CardSize(460, h)
	if body != "" {
		d.Add(caution.Label(body).FontSize(13).Color("$inkDim").Wrap().
			Anchor(caution.A{Left: px(20), Right: px(20), Top: px(16)}))
	}
	if len(buttons) > 0 {
		d.Add(caution.HStack().Gap(8).Anchor(caution.A{Right: px(20), Bottom: px(20)}).Kids(buttons...))
	}
	v.showDialog(d)
}

func (v *View) restartToUpdate() { v.confirmRestart(v.hub.UpdateReady()) }

func (v *View) confirmRestart(tag string) {
	if tag == "" {
		return
	}
	names := v.hub.midTurn()
	if len(names) == 0 && !v.hub.restartBusy() {
		v.closeDialog()
		go v.restartNow()
		return
	}
	head := "Restarting stops the turn these sessions are in. You can resume them after."
	if len(names) == 0 {
		head = "Restarting stops a session that is waiting on you or running helpers."
	}
	waiting := v.hub.idleRestart.Load()
	idle := caution.Button("Restart when idle").Primary().OnClick(func() { v.closeDialog(); v.hub.restartWhenIdle() })
	if waiting {
		head = "Switchboard will restart once every session is idle. " + head
		idle = caution.Button("Don't restart").OnClick(func() { v.closeDialog(); v.hub.cancelIdleRestart() })
	}
	v.showDialog(caution.Dialog("Restart to update to "+strings.TrimPrefix(tag, "v")+"?").CardSize(480, 168+18*float64(len(names))).Kids(
		caution.VStack().Gap(8).Align("stretch").Anchor(caution.A{Left: px(20), Right: px(20), Top: px(16)}).Kids(
			caution.Label(head).FontSize(13).Color("$inkDim").Wrap(),
			caution.Label(strings.Join(names, "\n")).FontSize(13).Wrap(),
		),
		caution.HStack().Gap(8).Anchor(caution.A{Right: px(20), Bottom: px(20)}).Kids(
			caution.Button("Cancel").OnClick(v.closeDialog),
			caution.Button("Restart now").OnClick(func() { v.closeDialog(); v.hub.cancelIdleRestart(); go v.restartNow() }),
			idle,
		),
	))
}

func (v *View) restartNow() {
	if err := v.hub.RestartToUpdate(); err != nil {
		v.restartFailed(err)
	}
}

func (v *View) restartFailed(err error) {
	v.s.Update(func() {
		v.showDialog(caution.Dialog("Could not update").CardSize(460, 190).Kids(
			caution.Label(restartFailureText(err)).FontSize(13).Color("$inkDim").Wrap().
				Anchor(caution.A{Left: px(20), Right: px(20), Top: px(16)}),
			caution.Button("OK").Primary().Anchor(caution.A{Right: px(20), Bottom: px(20)}).OnClick(v.closeDialog),
		))
	})
}

func restartFailureText(err error) string {
	if errors.As(err, new(installedButNotStarted)) {
		return err.Error() + "."
	}
	return err.Error() + ". Switchboard is still running the current version."
}

func (v *View) hostsChanged() {
	for _, a := range v.hub.Agents() {
		v.agentChanged(a)
	}
}
