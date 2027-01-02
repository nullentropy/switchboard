package main

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"math"
	"net"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	caution "github.com/nullentropy/caution"

	"switchboard/platform"
)

var px = caution.Px

func fill() caution.A { return caution.A{Left: px(0), Right: px(0), Top: px(0), Bottom: px(0)} }

const wallHiddenH = 100000

func keepHidden(in *caution.PanelNode) *caution.PanelNode {
	return caution.Panel().Anchor(caution.A{Left: px(0), Right: px(0), Top: px(0)}).Height(0).Clips().
		Kids(in.Anchor(caution.A{Left: px(0), Right: px(0)}))
}

const (
	tileW    = 380.0
	tileH    = 138.0
	wallPad  = 24.0
	gap      = 14.0
	consoleH = 76.0
	barPad   = 23.0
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

	root                  *caution.DockNode
	body                  *caution.PanelNode
	wall                  *caution.ScrollNode
	prOpen                *prDialog
	prSeen                map[*Agent]*prDraft
	area                  *caution.DockNode
	field                 *caution.PanelNode
	wallStack             *caution.StackNode
	wallHidden            *caution.PanelNode
	goals, uiGoals        *caution.StackNode
	goalChips             map[string]*goalChip
	goalLines             []caution.Node
	briefs                *caution.StackNode
	briefKey              string
	filterSlot, notesSlot wallSlot
	goalsSlot             wallSlot
	sections              []*section
	stats                 map[string]*caution.LabelNode
	console               *caution.PanelNode
	cmd                   *caution.TextAreaNode
	cmdPop                *popEditor
	barRow                *caution.StackNode
	boxes                 map[*Agent]*caution.TextAreaNode
	park                  *caution.PanelNode
	popped                *popEditor
	barH                  float64
	cmdTray               *tray
	tiles                 map[*Agent]*tile
	order, shown          []*Agent
	sel                   *Agent
	native                bool
	header                *caution.PanelNode
	statsRow              *caution.StackNode
	compact               *caution.RichTextNode
	spentStat             *caution.PanelNode
	goal                  string
	doneFilter            bool
	doneScreen            *caution.PanelNode
	doneList              *caution.StackNode
	focus                 *focusView
	hypr                  hyprfocus
	leadRows              map[*caution.PanelNode]leadRow
	review                *reviewView
	reviewSplit           bool
	shell, holder         *caution.PanelNode
	sideW                 float64
	railList              *caution.StackNode
	project               string
	hostOnly              string
	projNames             []string
	railFilt, wallFilt    filterSlot
	opOnly, opKey         string
	opMenus               bool
	barPick               *barPicker
	headMark              *caution.PanelNode
	rows                  map[*Agent]*railRow
	railPieces            map[string]caution.Node
	dialog                *caution.DialogNode
	bar                   *newBar
	blurred               []caution.Node
	barBodyW, barBodyH    float64
	settings              *settingsView
	askSend               func()
	barKey                string
	cols                  int
	set                   Settings
	lastPick              time.Time
	lastPickX, lastPickY  float64
	ui                    *uiMount
	uiCur                 map[string]any
	uiLimits              map[string]Limits
	uiBar, uiHidden, rule *caution.PanelNode
	uiNote                *caution.PanelNode
	scriptKeys            []func()
	keyOffs               []func()
	scriptAsked           string
	headBrand, headRight  *caution.StackNode
	uiHeadOn              bool
	uiHead                caution.Node
	fullscreen            bool
	slim                  bool
	winTitle              string
	showMu                sync.Mutex
	compactSent           sentSpans
	headAt                headerPlace
	headTitle             *caution.LabelNode
	newBtn                *caution.PanelNode
	toastBox              *caution.StackNode
	look                  themeLook
	lookSet               Settings
	backdrop, overlay     *caution.PanelNode
	spentW, compactW      float64
	idle                  idleFX
	sample                bool
	top                   *caution.PanelNode
	tour                  *tour
	newsChecked           bool
	arch                  archiveScreen
	srch                  searchScreen
	start                 startPanel
	recap                 goalRecaps
	limits                usageHeader
	update                updateButton
	clean                 cleanButton
	disp                  dispatcherLine
	term                  sessionTerms
	frame                 changeFrame
}

type archiveScreen struct {
	screen      *caution.PanelNode
	list, empty *caution.StackNode
	search      *caution.TextFieldNode
	left        map[*Agent]string
	checked     map[*Agent]bool
	rows        map[*Agent]*archRow
	query       string
}

type startPanel struct {
	shown, built  caution.Node
	agents, body  *caution.StackNode
	top           *caution.PanelNode
	icon          *caution.LabelNode
	wide          []caution.Node
	cards         [][2]caution.Node
	iconOn        bool
	archived      *caution.StackNode
	archivedLabel string
}

type goalRecaps struct {
	running   bool
	key, goal string
	list      []goalRecap
	pop       *caution.PanelNode
	chip      caution.Node
	seen      map[string]bool
}

type usageHeader struct {
	box          *caution.StackNode
	chip         *caution.PanelNode
	dialog       *caution.DialogNode
	cols         []caution.Node
	colNodes     []*caution.GridNode
	drawn        map[string]*limitGroup
	chipW, width float64
	chipKey      chipKey
}

type updateButton struct {
	btn  *caution.PanelNode
	mark *stateMark
	ver  *caution.LabelNode
	pick *caution.GlassNode
	run  updateRun
	tip  string
	w    float64
}

type cleanButton struct {
	btn         *caution.PanelNode
	pick        *caution.GlassNode
	icon        *stateMark
	ready, busy bool
}

type dispatcherLine struct {
	stateMark, msg *caution.PanelNode
	pin            *pinBar
	line           *caution.RichTextNode
	actions        *caution.StackNode
	pick           *caution.GlassNode
	text           string
	spans          []caution.Span
	width, msgH    float64
	pendKey        string
	lastState      State
	lineSent       sentSpans
}

type sessionTerms struct {
	open map[*Agent]*sessionTerm
	size float64
	look string
	menu bool
}

type changeFrame struct {
	mu     sync.Mutex
	agents []*Agent
	due    bool
	at     time.Time
}

func mountView(hub *Hub, native bool) func(s *caution.Session) caution.Node {
	return func(s *caution.Session) caution.Node {
		v := &View{s: s, hub: hub, tiles: map[*Agent]*tile{}, set: hub.Settings(), disp: dispatcherLine{lastState: -1}, native: native}
		if native {
			platform.SetDockIcon(appIcon)
		}
		root := v.build()
		hub.attach(v)
		if hub.firstRun.Swap(false) {
			hub.noteVersion()
			v.startTour()
		}
		platform.ReportStarted()
		go s.Update(func() { caretToEnd(v.cmd) })
		if list := hub.takeInterrupted(); len(list) > 0 {
			v.confirmResume(list)
		}
		if msg := hub.takeLaunchUpdateFailure(); msg != "" {
			v.updateDialog("Could not update", msg+".")
		}
		if msg := hub.takeStateNote(); msg != "" {
			v.updateDialog("Could not read saved sessions", msg+".")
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

func (v *View) stat(key, label string) *caution.PanelNode {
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
	return caution.Panel().Width(statW).Height(46).Kids(
		caution.VStack().Gap(0).Anchor(caution.A{Left: px(0), CenterY: px(0)}).Kids(n, caution.Label(label).FontSize(11).Color("$inkFaint")),
		caution.Glass().Anchor(fill()).OnPick(func(_, _ float64, _ caution.Node) { pick() }),
	)
}

func (v *View) menus() []caution.Menu {
	if m := v.termMenus(); m != nil {
		return m
	}
	return []caution.Menu{
		{Title: "Switchboard", App: true, Items: []caution.MenuItem{
			{Title: "Check for Updates…", OnPick: v.unlessTour(v.checkForUpdates)},
			{Title: "Settings…", Shortcut: v.km().menuKey("settings"), OnPick: v.unlessTour(v.openSettings)},
		}},
		{Title: "File", Items: []caution.MenuItem{
			{Title: "New Session…", Shortcut: v.km().menuKey("new"), OnPick: v.unlessTour(v.openNew)},
		}},
		{Title: "Session", Items: []caution.MenuItem{
			{Title: "Write a Message", Shortcut: v.km().menuKey("write"), OnPick: v.unlessTour(v.focusInput)},
			{Title: "Next Session That Needs You", Shortcut: v.km().menuKey("need"), OnPick: v.unlessTour(v.nextWaiting)},
			{Title: "Interrupt the Turn", Shortcut: v.km().menuKey("interrupt"), OnPick: v.unlessTour(v.interruptTarget)},
		}},
		{Title: "View", Items: []caution.MenuItem{
			{Title: "Commands…", Shortcut: v.km().menuKey("palette"), OnPick: v.unlessTour(v.openPalette)},
			{Title: "All Sessions", Shortcut: v.km().menuKey("all"), OnPick: v.unlessTour(v.closeFocus)},
			{Title: "Hyprfocus", Shortcut: v.km().menuKey("hyprfocus"), OnPick: v.unlessTour(v.toggleHyprfocus)},
			{Title: "Zoom In", Shortcut: v.km().menuKey("zoomIn"), OnPick: func() { v.zoomBy(1) }},
			{Title: "Zoom Out", Shortcut: v.km().menuKey("zoomOut"), OnPick: func() { v.zoomBy(-1) }},
			{Title: "Actual Size", Shortcut: v.km().menuKey("zoomReset"), OnPick: func() { v.zoomBy(0) }},
		}},
		{Title: "Help", Items: []caution.MenuItem{
			{Title: "Keyboard Shortcuts", OnPick: v.unlessTour(v.openShortcuts)},
			{Title: "Report a Problem…", OnPick: v.unlessTour(v.reportProblem)},
		}},
	}
}

func (v *View) unlessTour(fn func()) func() {
	return func() {
		if v.tour == nil {
			fn()
		}
	}
}

func (v *View) build() *caution.PanelNode {
	s := v.s
	v.winTitle = "Switchboard"
	if !v.sample {
		s.SetTitle(v.winTitle)
		s.SetTheme(themeTokens(v.set, v.set.Theme))
		s.SetMetrics(caution.MetricsCompact)
		s.PreloadSounds(soundNeed)
		s.AddFont("Inter", interURI)
		s.AddFont("JetBrains Mono", monoURI)
		s.AddFont("Lucide", iconURI)
		v.applyFonts(v.set)
		s.SetMenu(v.menus()...)
		v.bindKeys()
		v.bindScriptKeys()
	}

	v.stats = map[string]*caution.LabelNode{}
	v.opMenus = len(v.set.Operators) > 0
	v.limits.box = caution.HStack().Gap(limitsGap).Align("center")
	v.buildUpdateButton()
	v.drawUpdate()
	v.drawLimits()
	v.compact = caution.RichText().FontSize(12).Color("$inkDim")
	v.spentStat = v.stat("spent", "Spent")
	v.statsRow = caution.HStack().Gap(statGap).Align("center").Kids(
		v.stat("need", stateWords["need"]), v.stat("work", stateWords["work"]), v.stat("done", stateWords["done"]), v.spentStat,
	)
	v.headTitle = caution.Label(appName).FontSize(15).Weight(650)
	v.headMark = brandMark()
	v.headBrand = caution.HStack().Gap(brandGap).Align("center").Kids(v.headMark, v.headTitle)
	v.newBtn = newSessionButton(v.openNew)
	v.buildClean()
	v.headRight = caution.HStack().Gap(rightGap).Align("center").Anchor(caution.A{Right: px(headerPadR), CenterY: px(0)})
	if !v.sample {
		s.OnFullscreen(v.setFullscreen)
	}
	v.uiHidden = caution.Panel()
	v.header = caution.Panel().Dock("top").Height(v.headerH(false)).Bg("$titlebar").WindowDrag().Kids(keepHidden(v.uiHidden), v.headBrand, v.headRight)
	v.fitHeader()
	v.rule = caution.Panel().Dock("top").Height(1).Bg("$edgeSoft")
	v.uiBar = caution.Panel().Dock("top").Height(0).Bg("$bg")
	v.loadUI()
	v.drawBar()

	v.cols = colsFor(s.Viewport())
	v.wall = caution.Scroll().Anchor(fill()).Kids(v.buildWall(), keepHidden(v.wallHidden))
	v.start.built = v.buildEmpty()
	v.start.shown = v.start.built

	floor := caution.Glass().Anchor(fill()).OnPick(func(x, y float64, _ caution.Node) {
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
	v.area = caution.Dock().Anchor(fill()).Kids(v.console, v.barPick.panel, v.cmdTray.box, v.disp.msg, v.field)
	v.cmdPop.box, v.cmdPop.parts, v.cmdPop.dock, v.cmdPop.pane = v.console, []caution.Node{v.barPick.panel, v.cmdTray.box}, v.area, v.area
	v.cmdPop.foot = func() float64 { return propH(v.disp.msg) }
	if !v.sample {
		s.OnFileDrop(v.dropFiles)
	}
	v.backdrop = caution.Panel().Anchor(fill())
	v.overlay = caution.Panel().Anchor(fill())
	v.body = caution.Panel().Bg("$bg").Kids(v.backdrop, v.area)
	v.cmdPop.host = v.body
	v.applyLook(v.set)

	for _, a := range v.hub.Agents() {
		v.addTile(a)
	}
	v.layoutWall()
	v.syncEmpty()
	v.refreshSummary()
	v.updateDispatcher(v.hub.Dispatcher.Status())

	if !v.sample {
		s.OnResize(func(w, h float64) {
			v.resized(w, h)
			if v.tour != nil {
				v.tour.resized(w, h)
			}
		})
	}

	v.root = caution.Dock().Anchor(fill()).Kids(v.header, v.uiBar, v.rule, v.body)
	v.refreshUI()
	v.s.OnFocus(func(on bool) {
		if v.focus == nil {
			return
		}
		if on {
			v.focus.arrive()
		} else {
			v.focus.depart()
		}
	})
	if !v.sample {
		v.watchIdle()
		if l := v.hub.takeLink(); l != nil {
			v.showLink(*l)
		}
	}
	v.toastBox = caution.VStack().Gap(toastGap).Align("end")
	v.top = caution.Panel().Kids(v.root, v.overlay, v.toastBox)
	return v.top
}

func (v *View) resized(w, h float64) {
	v.fitHeader()
	v.fitEmpty()
	if v.bar != nil && v.bar.open() {
		v.bar.refit()
	}
	if v.settings != nil {
		v.settings.fit()
	}
	v.fitConsole(w, h)
	v.popped.place()
	if v.goals.NumKids() > 0 {
		v.layoutGoals()
	}
	if c := colsFor(w, h); c != v.cols {
		v.cols = c
		for _, sec := range v.sections {
			switch {
			case sec.inbox:
			case miniGroup(sec.key):
				sec.body.(*caution.GridNode).SetColumns(gridCols(c + 1))
			default:
				sec.body.(*caution.GridNode).SetColumns(gridCols(c))
			}
		}
	}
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
	v.applyLead()
}

type headerPlace struct {
	inset, statsX float64
	uiHead        caution.Node
	placed        bool
}

func (v *View) placeHeader() {
	inset := v.titleInset()
	title := v.headTitle == nil || v.headTitle.Parent() != nil
	brandEnd := inset + headerPadL + brandIconW
	if title {
		brandEnd += brandGap + textW(appName, 15, false)
	}
	if v.update.btn != nil && v.update.btn.Parent() != nil {
		brandEnd += brandGap + v.update.w
	}
	statsX := statsAt(inset, title, brandEnd)
	at := headerPlace{inset, statsX, v.uiHead, true}
	if at == v.headAt {
		return
	}
	v.headAt = at
	v.headBrand.Anchor(caution.A{Left: px(headerPadL + inset), CenterY: px(0)})
	v.statsRow.Base().Anchor(caution.A{Left: px(statsX), CenterY: px(0)})
	v.compact.Base().Anchor(caution.A{Left: px(statsX), CenterY: px(0)})
	if v.uiHead != nil {
		v.uiHead.Base().Anchor(caution.A{Left: px(inset), Right: px(0), Top: px(0), Bottom: px(0)})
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

func (v *View) buildConsole() *caution.PanelNode {
	d := v.hub.Dispatcher
	v.disp.stateMark = caution.Panel().Width(8).Height(8).Radius(4).Anchor(caution.A{Left: px(20), Top: px(dMsgPad + (dMsgLine-8)/2)})
	v.disp.line = linkText(nil, v.openLink).ClickThrough().FontSize(12).Color("$inkDim").Anchor(caution.A{Left: px(dMsgLeft), Right: px(16), Top: px(dMsgPad)})
	v.disp.pin = newPinBar()
	v.disp.pick = caution.Glass().HoverFill("$hover").Anchor(fill()).Tip("Open the dispatcher conversation").OnPick(func(_, _ float64, _ caution.Node) { v.openFocus(d) })
	v.disp.msg = caution.Panel().Dock("bottom").Height(0).Bg("$titlebar").Clips().Kids(
		caution.Panel().Height(1).Bg("$edgeSoft").Anchor(caution.A{Left: px(0), Right: px(0), Top: px(0)}),
		v.disp.stateMark, v.disp.pick, v.disp.line, v.disp.pin.node)
	v.disp.actions = caution.HStack().Gap(6).Align("center")
	if v.s != nil {
		v.fitConsole(v.s.Viewport())
	}
	v.cmd = caution.TextArea("").Rows(2).MaxRows(4).EnterSends()
	v.barH = consoleH
	v.barPick = newBarPicker(v)
	v.wireBar()
	v.cmdPop = newPopEditor(v, v.cmd)
	v.barRow = caution.HStack().Gap(10).Align("end")
	sendW := labelW("Send", 13, 600) + 32
	v.cmdPop.fit = func(h float64) {
		if h <= 0 {
			v.cmd.Rows(2).MaxRows(4)
			return
		}
		n := v.rowsIn(h - barPad - propH(v.cmdTray.box) - propH(v.barPick.panel))
		v.cmd.Rows(n).MaxRows(n)
	}
	return caution.Panel().Dock("bottom").Height(v.barH).Bg("$titlebar").Clips().Kids(
		caution.Panel().Height(1).Bg("$edgeSoft").Anchor(caution.A{Left: px(0), Right: px(0), Top: px(0)}),
		v.cmdPop.btn.Anchor(caution.A{Right: px(16 + sendW - popBtn), Top: px(barPad / 2)}),
		v.barRow.Anchor(caution.A{Left: px(16), Right: px(16), Bottom: px(barPad / 2)}).Kids(
			caution.Panel().Width(16).Height(32).Kids(icon(icSparkles, 16, "$accent").Anchor(caution.A{Left: px(0), CenterY: px(0)})),
			v.cmd.Base().Grow(1),
			caution.HStack().Gap(10).Align("center").Kids(v.disp.actions,
				caution.Button("Send").Primary().Width(sendW).OnClick(func() {
					v.submitBar(valueOf(v.cmd))
					v.cmd.Base().Focus()
				}))),
	)
}

func shortcutsHint(open func()) *caution.PanelNode {
	return caution.Panel().Width(textW("Shortcuts", 11, false)+kbdW("?")+22).Height(24).Radius(6).Kids(
		caution.HStack().Gap(5).Align("center").Anchor(caution.A{Left: px(6), CenterY: px(0)}).Kids(
			kbd("?"), caution.Label("Shortcuts").FontSize(11).Color("$inkFaint")),
		caution.Glass().HoverFill("$hover").Anchor(fill()).Tip("Every keyboard shortcut").
			OnPick(func(_, _ float64, _ caution.Node) { open() }),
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
	if v.runScriptVerb(text) {
		v.cmd.ClearValue()
		v.keepBarDraft()
		return
	}
	if v.barPick.open(text) && v.barPick.tab(false, text, -1) {
		return
	}
	v.cmd.ClearValue()
	v.barPick.show(nil)
	v.cmdPop.collapse()
	imgs := v.cmdTray.take()
	v.keepBarDraft()
	go v.hub.Dispatcher.SendImages(v.routeOperator(text), imgs)
}

func (v *View) wireBar() {
	v.cmd.Placeholder("Ask the dispatcher to start, steer or report on sessions, or to run a goal as a swarm")
	v.cmd.OnHeight(func(h float64) {
		v.barH = h + barPad
		v.console.Height(v.barH)
	})
	v.cmd.OnInput(func(s string) {
		v.barPick.input(s)
		v.keepBarDraft()
	})
	v.cmd.OnSubmit(v.submitBar)
	v.cmd.OnLargePaste(v.largePaste(v.hub.Dispatcher))
	v.barPick.wire()
}

func (v *View) dockBar() {
	v.cmdTray.box.Bg("$titlebar")
	v.cmdTray.onChange = v.keepBarDraft
	v.barRow.Insert(1, v.cmd)
	setKids(v.area, []caution.Node{v.console, v.barPick.panel, v.cmdTray.box, v.disp.msg, v.field})
	v.wireBar()
}

func (v *View) composerFor(a *Agent, text string) (*caution.TextAreaNode, bool) {
	if a == v.hub.Dispatcher && v.cmd != nil {
		return v.cmd, true
	}
	if ta := v.boxes[a]; ta != nil {
		return ta, true
	}
	if v.boxes == nil {
		v.boxes = map[*Agent]*caution.TextAreaNode{}
	}
	ta := caution.TextArea(text)
	v.boxes[a] = ta
	return ta, false
}

func (v *View) keepBarDraft() {
	v.hub.SetBarDraft(Draft{Text: valueOf(v.cmd), Images: v.cmdTray.imgs})
}

func caretToEnd(n *caution.TextAreaNode) {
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
	v.disp.width = w - dMsgLeft - 16
	v.drawDispatcherLine()
}

func (v *View) drawDispatcherLine() {
	lines := dispatcherLines(v.disp.text, v.disp.width)
	v.disp.msgH = 2*dMsgPad + float64(len(lines))*dMsgLine
	v.disp.lineSent.set(v.disp.line, reflowSpans(v.disp.spans, strings.Join(lines, "\n")))
	v.disp.msg.Height(v.disp.msgH)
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
	v.focus.dropSubs()
	v.focus.composer.Focus()
}

func (v *View) focusCommand() {
	if v.focus != nil && v.focus.a == v.hub.Dispatcher {
		v.closeDialog()
		v.focus.dropSubs()
		v.focus.composer.Focus()
		return
	}
	v.closeFocus()
	v.closeDialog()
	v.cmd.Base().Focus()
}

func (v *View) updateDispatcher(s Status) {
	tok := "$" + stateToken(s.State)
	v.disp.stateMark.Bg(tok)
	v.disp.pin.set(s.Pins)
	line, color := "Dispatcher is idle", "$inkFaint"
	var reply []caution.Span
	switch out := s.Latest; out.Kind {
	case EntryAssistant:
		reply = markdownSpans(out.Text)
		line, color = spanText(reply), "$inkDim"
	case EntryWidget:
		line, color = "Dispatcher shows a "+out.Text, "$inkDim"
		if out.Title != "" {
			line += ": " + out.Title
		}
	}
	if s.State == Working || s.State == Starting {
		line, color = "Dispatcher: "+strings.TrimPrefix(s.Activity, "mcp__switchboard__"), "$inkDim"
	} else if w := v.hub.dispatcherWarning(); w != "" {
		line, color = w, "$stNeed"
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
	v.disp.spans = collapseSpans(reply)
	v.disp.text = spanText(v.disp.spans)
	v.disp.line.Color(color)
	v.drawDispatcherLine()

	key := ""
	if len(s.Pending) > 0 {
		key = s.Pending[0].ReqID
	}
	if key != v.disp.pendKey || s.State != v.disp.lastState {
		v.disp.pendKey, v.disp.lastState = key, s.State
		v.disp.actions.Clear()
		d := v.hub.Dispatcher
		if key != "" {
			p := s.Pending[0]
			code, isScript := p.Input["script"].(string)
			isScript = isScript && p.Tool == "save_script"
			if isScript {
				v.disp.actions.Add(caution.Button("Show script").OnClick(func() { v.showScriptAsk(d, p, code) }))
			}
			v.disp.actions.Add(caution.Button("Deny").OnClick(func() { d.Answer(p.ReqID, false, false, nil) }))
			v.disp.actions.Add(caution.Button("Allow").Primary().OnClick(func() { d.Answer(p.ReqID, true, false, nil) }))
			if isScript && v.scriptAsked != p.ReqID {
				v.scriptAsked = p.ReqID
				v.showScriptAsk(d, p, code)
			}
		}
		if s.State == Working || s.State == Starting {
			v.disp.actions.Add(caution.Button("Interrupt").Tip("Interrupt the dispatcher").OnClick(d.Interrupt))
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
		cols[i] = caution.GridCol{Grow: 1, Align: "stretch"}
	}
	return cols
}

func (v *View) syncEmpty() {
	if len(v.order) == 0 && v.start.shown.Parent() == nil {
		v.wall.Remove()
		v.field.Insert(1, v.start.shown)
		if later := v.later(); later != nil {
			later(0, v.fitEmpty)
		}
	} else if len(v.order) > 0 && v.start.shown.Parent() != nil {
		v.start.shown.Remove()
		v.field.Insert(1, v.wall)
	}
}

func (v *View) addTile(a *Agent) {
	t := newTile(v, a)
	v.tiles[a] = t
	v.order = append(v.order, a)
	t.update(a.Status())
}

func (v *View) agentAdded(a *Agent) {
	v.s.Update(func() {
		if v.tiles[a] == nil {
			v.addTile(a)
			v.layoutWall()
			v.syncEmpty()
			v.refreshSummary()
		}
		v.refreshUI()
		v.reviewSessionChanged(a)
	})
}

func (v *View) agentRemoved(a *Agent) {
	v.s.Update(func() {
		v.reviewSessionChanged(a)
		v.dropTerm(a)
		delete(v.rows, a)
		delete(v.prSeen, a)
		delete(v.arch.left, a)
		delete(v.arch.checked, a)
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
	if ta := v.boxes[a]; ta != nil {
		ta.Remove()
		delete(v.boxes, a)
	}
	for i, x := range v.order {
		if x == a {
			v.order = append(v.order[:i:i], v.order[i+1:]...)
			break
		}
	}
	if v.sel == a {
		v.sel = nil
	}
	v.layoutWall()
	if next != nil {
		v.switchTo(next)
	}
	return true
}

var frameGap = 16 * time.Millisecond

func (v *View) agentChanged(a *Agent) {
	v.frame.mu.Lock()
	if !slices.Contains(v.frame.agents, a) {
		v.frame.agents = append(v.frame.agents, a)
	}
	due := v.frame.due
	v.frame.due = true
	wait := frameGap - time.Since(v.frame.at)
	v.frame.mu.Unlock()
	switch {
	case due:
	case frameGap <= 0:
		v.showChanged()
	default:
		time.AfterFunc(max(0, wait), v.showChanged)
	}
}

func (v *View) showChanged() {
	v.showMu.Lock()
	defer v.showMu.Unlock()
	v.frame.mu.Lock()
	list := v.frame.agents
	v.frame.agents, v.frame.due, v.frame.at = nil, false, time.Now()
	v.frame.mu.Unlock()
	snaps := make([]Status, len(list))
	for i, a := range list {
		snaps[i] = a.Status()
	}
	v.s.Update(func() {
		for i, a := range list {
			v.showAgent(a, snaps[i])
		}
		v.refreshSummary()
		v.refreshUI()
		v.syncIdle()
	})
}

func (v *View) showAgent(a *Agent, snap Status) {
	if a == v.hub.Dispatcher {
		v.updateDispatcher(snap)
		if v.settings != nil && settingsTabs[v.settings.tab].name == "Agents" {
			v.settings.refresh(v.hub.Settings())
		}
	}
	v.updateTile(a, snap)
	v.finishChanged(a, snap)
	v.reviewAgentChanged(a, snap)
	if v.focus != nil {
		v.updateRow(a, snap)
		if v.focus.a == a {
			v.focus.update(a.Snapshot())
		}
	}
}

func (v *View) updateTile(a *Agent, snap Status) {
	t := v.tiles[a]
	if t == nil {
		return
	}
	was, card := groupOf(t.state), t.card
	state, title, goal := t.state, t.snap.Meta.Title, t.snap.Meta.Goal
	t.update(snap)
	if groupOf(t.state) != was || t.card != card ||
		(goal != "" || snap.Meta.Goal != "") && (t.state != state || snap.Meta.Title != title || snap.Meta.Goal != goal) {
		v.layoutWall()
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
		fontsChanged := textLook(set) != textLook(v.set)
		keysChanged := !maps.EqualFunc(set.Keys, v.set.Keys, slices.Equal[[]string])
		v.set = set
		if keysChanged && !v.sample {
			v.rebindKeys()
		}
		if fontsChanged && !v.sample {
			v.applyFonts(set)
			v.refitText()
		}
		v.drawUpdate()
		v.syncOperatorUI()
		v.syncMenuBar()
		if themeChanged {
			v.applyTheme(set)
		}
		if v.settings != nil {
			v.settings.refresh(set)
		}
		if v.focus != nil {
			v.focus.loadFinish()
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
		t.statusThinking.retint(set)
		t.icon.retint(set)
		t.miniIcon.retint(set)
	}
	for _, r := range v.rows {
		r.lineThinking.retint(set)
		r.icon.retint(set)
	}
	if v.clean.icon != nil {
		v.clean.icon.retint(set)
	}
	if f := v.focus; f != nil {
		f.restyle()
		f.activityThinking.retint(set)
		f.head.icon.retint(set)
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
	v.checkCleanup()
	v.checkRecaps()
	if !v.sample {
		if title := windowTitle(count["need"]); title != v.winTitle {
			v.winTitle = title
			v.s.SetTitle(title)
		}
		v.syncMenuBar()
	}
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
		v.stats[k].SetText(fmt.Sprint(count[k])).Color(c)
	}
	spent := cost.String()
	v.spentW = math.Ceil(drawnW(spent, 22, caution.TextOpts{Weight: 650}))
	v.stats["spent"].SetText(spent).Color(map[bool]string{true: "$ink", false: "$inkFaint"}[cost.known > 0])
	v.spentStat.Width(max(statW, v.spentW))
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
	v.compactSent.set(v.compact, spans)
	return count
}

func (v *View) tick() {
	v.checkNews()
	for _, t := range v.tiles {
		if t.state == Working || t.state == Starting || t.state == NeedsYou {
			t.tickClock()
		}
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
	v.unblur()
	v.syncIdle()
}

func (v *View) showDialog(d *caution.DialogNode) {
	if v.dialog != nil {
		d.NoFade()
	}
	v.closeDialog()
	v.dialog = d.OnDismiss(v.closeDialog)
	v.body.Add(d)
	v.blurBehind(d)
	v.fitDialog()
	v.syncIdle()
}

func (v *View) fitDialog() {
	switch {
	case v.dialog == nil:
	case v.bar != nil && v.bar.open():
		v.bar.size()
	default:
		v.dialog.Anchor(caution.A{Left: px(0), Right: px(0), Top: px(v.bodyTop()), Bottom: px(0)})
	}
}

func (v *View) bodyTop() float64 {
	top := 0.0
	for _, n := range []*caution.PanelNode{v.header, v.uiBar, v.rule} {
		if n == nil || n.Parent() == nil {
			continue
		}
		if hidden, _ := n.Prop("hidden").(bool); !hidden {
			h, _ := n.Prop("height").(float64)
			top += h
		}
	}
	return top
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

func (v *View) openRename(a *Agent) {
	field := caution.TextField(a.meta().Title)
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

func valueOf(n caution.Node) string {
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
		v.drawUpdateInline()
		v.syncUpdateRestart()
		v.refreshUI()
	})
}

func (v *View) drawUpdate() {
	tag := v.hub.UpdateReady()
	version := strings.TrimPrefix(tag, "v")
	restarting := v.hub.restarting.Load()
	glyph, color := icUpdateReady, "$accent"
	switch {
	case restarting:
		glyph, color = icLoader, "$stWork"
		v.update.tip = "Restarting into " + version + "…"
	case tag != "" && v.hub.idleRestart.Load():
		glyph = icPause
		v.update.tip = "Restarts into " + version + " once every session is idle"
	case tag != "":
		v.update.tip = "Update " + version + " is ready"
	default:
		v.update.tip = ""
	}
	v.update.mark.set(v.set, glyph, color)
	v.update.ver.SetText(version).Color(color)
	v.update.w = updateButtonW(version)
	v.update.btn.Width(v.update.w)
	v.update.pick.Tip(v.update.tip).Disabled(restarting)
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
	dlg                    *caution.DialogNode
	bar                    *caution.ProgressNode
	pctLabel               *caution.LabelNode
	box, ctl               *caution.StackNode
	readyDlg               *caution.DialogNode
	restartBtn             *caution.ButtonNode
}

func (v *View) checkForUpdates()       { v.runUpdate(false, false) }
func (v *View) checkForUpdatesInline() { v.runUpdate(true, false) }
func (v *View) downloadUpdate()        { v.runUpdate(false, true) }
func (v *View) downloadUpdateInline()  { v.runUpdate(true, true) }

func (v *View) runUpdate(inline, download bool) {
	u := &v.update.run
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
		u := &v.update.run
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
			u.bar.SetValue(u.pct)
			u.pctLabel.SetText(percent(u.pct))
		}
	})
}

func percent(f float64) string { return fmt.Sprintf("%d%%", int(f*100)) }

func (v *View) showUpdateDialog() {
	u := &v.update.run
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
	u := &v.update.run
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
		u.restartBtn = v.restartButton(tag)
		v.updateDialog("Switchboard "+next+" is ready", have+" Restart Switchboard to update.",
			caution.Button("Later").OnClick(v.closeDialog), u.restartBtn)
		u.readyDlg = v.dialog
	default:
		v.updateDialog("Switchboard "+next+" is available", have+" Automatic updates are off.",
			caution.Button("Later").OnClick(v.closeDialog),
			caution.Button("Update").Primary().OnClick(v.downloadUpdate))
	}
}

func (v *View) updateInlineText() string {
	u := &v.update.run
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
	u := &v.update.run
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
		u.box.Add(caution.Progress(u.pct).Width(160))
	}
	switch {
	case u.busy || u.err != nil || u.tag == "":
	case u.ready:
		u.ctl.Add(v.restartButton(u.tag))
	default:
		u.ctl.Add(caution.Button("Update").Primary().OnClick(v.downloadUpdateInline))
	}
	u.ctl.Add(caution.Button("Check now").OnClick(v.checkForUpdatesInline))
}

func (v *View) restartButton(tag string) *caution.ButtonNode {
	b := caution.Button("Restart").Primary().OnClick(func() { v.confirmRestart(tag) })
	if v.hub.restarting.Load() {
		b.SetLabel("Restarting…").Disabled(true)
	}
	return b
}

func (v *View) syncUpdateRestart() {
	u := &v.update.run
	if u.restartBtn == nil || v.dialog == nil || v.dialog != u.readyDlg {
		return
	}
	if v.hub.restarting.Load() {
		u.restartBtn.SetLabel("Restarting…").Disabled(true)
	} else {
		u.restartBtn.SetLabel("Restart").Disabled(false)
	}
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

func (v *View) updateDialog(title, body string, buttons ...caution.Node) {
	if len(buttons) == 0 && body != "" {
		buttons = []caution.Node{caution.Button("OK").Primary().OnClick(v.closeDialog)}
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
	if tag == "" || v.hub.restarting.Load() {
		return
	}
	names := v.hub.midTurn()
	if len(names) == 0 && !v.hub.restartBusy() {
		if v.dialog == nil || v.dialog != v.update.run.readyDlg {
			v.closeDialog()
		}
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

func (v *View) parked() *caution.PanelNode {
	if v.park == nil {
		v.park = caution.Panel().Hidden(true)
		v.body.Add(v.park)
	}
	return v.park
}
