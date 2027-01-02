package main

import (
	"cmp"
	"fmt"
	"maps"
	"slices"
	"strings"
	"time"

	caution "github.com/nullentropy/caution"

	"switchboard/driver"
	"switchboard/opmem"
	"switchboard/repo"
	"switchboard/widget"
)

type shown struct {
	rev      int
	gutter   *caution.LabelNode
	body     *caution.StackNode
	mark     *stateMark
	timer    *caution.LabelNode
	start    time.Time
	end      time.Time
	detail   *caution.StackNode
	open     bool
	sum      *caution.RichTextNode
	stat     *caution.RichTextNode
	hit      *caution.GlassNode
	isDiff   bool
	dv       *diffView
	run      *toolRun
	idx      int
	wid      string
	drawn    time.Time
	due      bool
	at       time.Time
	tip      string
	tipDue   time.Time
	text     *caution.RichTextNode
	spans    []caution.Span
	out      *caution.RichTextNode
	outSpans []caution.Span
	unlinked string
}

type focusView struct {
	v *View
	a *Agent

	node, card, statusBar *caution.PanelNode
	list                  *caution.StackNode
	scroll                *caution.ScrollNode
	activity, clock       *caution.LabelNode
	bar                   *caution.ShaderNode
	composer              *caution.TextAreaNode
	reused                bool
	composeBar            *caution.PanelNode
	feed, more            *caution.StackNode
	note                  *caution.LabelNode
	noteBar               *caution.PanelNode
	finish                *caution.PanelNode
	finishCLI             string
	op                    *opSlot
	tray                  *tray
	pop                   *popEditor
	flags                 *flagRow
	flagList              []tileFlag
	chg                   *changesPane
	term                  *termPane
	web                   *browserPane

	shown            []shown
	from             int
	chunks           []chunk
	opened           bool
	run              *toolRun
	state            State
	turnFrom         time.Time
	cost             string
	asks             []userRow
	mention          *mentions
	ctxUsed          int
	ctxWindow        int
	activityThinking thinkingLabel
	busy             *busyAnim
	cleared          int
	queued           string
	editing          int
	subsOK           bool
	cmdCut           bool
	expanded         string
	archived         bool
	subv             *subView
	host             *subView
	newAt            int
	newLine          *caution.StackNode
	viewing          bool
	find             *findBar
	linker           *fileLinker
	linkerKey        string
	head             focusHeader
	picks            sessionPicks
	prompt           promptPanel
	work             workPanel
	pins             pinStrip
	memory           memoryPanel
}

type focusHeader struct {
	node, row, titleRow, ends, back *caution.StackNode
	top, stateBox                   *caution.PanelNode
	title, stateLabel, sub          *caution.LabelNode
	icon                            *stateMark
	topW, lead, guess               float64
	placed                          [2]float64
	titleText, stateText            string
	stateHit                        bool
}

type sessionPicks struct {
	mode, agent, effort *caution.PanelNode
	modeKey, agentKey   string
	modes               []string
}

type promptPanel struct {
	node       *caution.StackNode
	dialog     *caution.DialogNode
	key, asked string
}

type workPanel struct {
	node         *caution.PanelNode
	summary      *caution.LabelNode
	key          string
	timers       []workTimer
	steps        []*caution.LabelNode
	expanded     bool
	countText    string
	longestSince time.Time
}

type memoryPanel struct {
	node   *caution.PanelNode
	gen    int64
	op     string
	loaded bool
	open   bool
	list   []opmem.Entry
}

type workTimer struct {
	start time.Time
	label *caution.LabelNode
}

type userRow struct {
	row  *caution.StackNode
	text string
	n    int
	done bool
}

type chunk struct {
	node, gap *caution.StackNode
	lo, hi    int
	built     bool
	counts    gapCounts
}

type gapCounts struct{ next, prev, hidden int }

const (
	openWindow  = 100
	earlierStep = 200
)

func (v *View) openFocus(a *Agent) {
	if v.showFocus(a) && a.Status().State != NeedsYou {
		v.focus.composer.Focus()
	}
}

func (v *View) showFocus(a *Agent) bool {
	v.closeReview()
	if v.srch.from != a {
		v.srch.from = nil
	}
	if v.focus != nil {
		if v.focus.a == a {
			return false
		}
		v.focus.cancelEdit()
		v.focus.keepDraft()
		v.focus.web.stop()
		v.focus.depart()
		v.focus.release()
		v.focus.node.Remove()
		v.dropLeadRows(v.focus)
		v.focus = nil
	}
	v.cmdPop.collapse()
	v.closeDialog()
	v.setCompact(true)
	f := &focusView{v: v, a: a, state: -1, newAt: -1, archived: v.hub.isArchived(a)}
	f.build()
	v.focus = f
	v.syncMenus()
	if v.shell == nil {
		v.buildShell()
	}
	v.focusHolder().Add(f.node)
	f.setLead(v.focusLead())
	if v.shell.Parent() == nil {
		v.body.Add(v.shell)
	}
	if !f.archived {
		f.composeBar.Insert(0, f.composer)
	}
	if !f.reused {
		caretToEnd(f.composer)
	}
	v.layoutRail()
	f.arrive()
	f.update(a.Snapshot())
	f.measureHead()
	v.syncIdle()
	return true
}

func (v *View) closeFocus() {
	if v.focus == nil {
		return
	}
	if v.hypr.on {
		v.restoreChrome()
	}
	v.closeDialog()
	v.focus.cancelEdit()
	v.focus.keepDraft()
	v.focus.web.stop()
	v.focus.depart()
	back := v.focus.archived
	found := v.srch.from == v.focus.a
	v.srch.from = nil
	v.focus.release()
	v.focus.node.Remove()
	v.shell.Remove()
	v.dropLeadRows(v.focus)
	v.focus = nil
	v.syncMenus()
	v.setCompact(false)
	v.syncIdle()
	switch {
	case found:
		v.openSearch()
	case back && !v.archivedOpen():
		v.openArchived()
	}
}

func (v *View) setCompact(on bool) {
	v.slim = on
	if v.uiHeadOn {
		v.uiHidden.Height(v.headerH(on))
		return
	}
	v.header.Height(v.headerH(on))
	v.fitHeader()
}

type focusPane interface{ close() }

func (f *focusView) showPane(p focusPane, node *caution.PanelNode) {
	for _, other := range []focusPane{f.chg, f.term, f.web} {
		if other != p {
			other.close()
		}
	}
	f.node.Add(node)
}

func (f *focusView) showAgent(s Status) {
	line := providerName(s.Meta.Provider)
	if s.Meta.Model != "" {
		line += " · " + s.Meta.Model
	}
	effort := s.effort()
	if effort != "" {
		line += " · " + effort + " effort"
	}
	glyph, ink := sessionGlyph(f.v.set, s.Meta, "$inkFaint")
	key := line + "|" + glyph + "|" + ink
	if key == f.picks.agentKey {
		return
	}
	f.picks.agentKey = key
	c := inkChip(line, glyph, ink)
	f.picks.agent.Clear()
	f.picks.agent.Width(textW(line, 11, false) + 30).Add(c)

	f.picks.effort.Clear()
	opts := f.v.hub.efforts(s.Meta.Provider, s.Meta.Model)
	if opts == nil {
		f.picks.effort.Width(0)
		return
	}
	names, cur := effortChoices(opts, effort)
	items := make([]caution.ContextItem, len(names))
	for i, n := range names {
		items[i] = caution.ContextItem{Title: n, Checked: i == cur, OnPick: func() {
			if slices.Contains(opts, n) {
				go f.a.SetEffort(n)
			}
		}}
	}
	chip := menuChip(icBrain, names[cur], "Reasoning effort", items)
	f.picks.effort.Width(propW(chip)).Add(chip)
}

func (f *focusView) showMode(mode string) {
	key := mode + "|" + strings.Join(f.picks.modes, ",")
	if key == f.picks.modeKey {
		return
	}
	f.picks.modeKey = key
	if f.a.meta().readOnly() {
		f.picks.mode.Clear().Width(0)
		return
	}
	cur := indexOf(modes, mode)
	items := make([]caution.ContextItem, len(modes))
	for i, m := range modes {
		items[i] = caution.ContextItem{Title: modeLabels[i], Checked: i == cur,
			Disabled: f.picks.modes != nil && !slices.Contains(f.picks.modes, m),
			OnPick:   func() { f.pickMode(m) }}
	}
	c := menuChip(icHand, modeLabels[cur], "Permission mode", items)
	f.picks.mode.Clear()
	f.picks.mode.Width(propW(c)).Add(c)
}

func (f *focusView) loadAllowedModes() {
	if f.v.s == nil {
		return
	}
	m := f.a.meta()
	go func() {
		allowed := f.v.hub.allowedModes(m.Host, m.Cwd, m.Repo)
		f.v.s.Update(func() {
			f.picks.modes = allowed
			f.showMode(f.a.meta().Mode)
			f.fitHead()
		})
	}()
}

func menuChip(glyph, text, tip string, items []caution.ContextItem) *caution.PanelNode {
	return caution.Panel().Width(textW(text, 11, false)+30).Height(22).Bg("$panelAlt").Radius(5).Border("$edgeSoft", 1).
		Tip(tip).PopMenu(items...).Kids(
		icon(glyph, 11, "$inkFaint").Anchor(caution.A{Left: px(7), CenterY: px(0)}),
		caution.Label(text).FontSize(11).Weight(550).Color("$inkDim").Anchor(caution.A{Left: px(22), CenterY: px(0)}))
}

func effortChoices(opts []string, effort string) ([]string, int) {
	if cur := slices.Index(opts, effort); cur >= 0 {
		return opts, cur
	}
	return append([]string{"Default"}, opts...), 0
}

func (f *focusView) build() {
	a := f.a
	snap := a.Status()
	f.head.title = caution.Label("").FontSize(15).Weight(650)
	f.head.stateLabel = caution.Label("").FontSize(12).Weight(550).Anchor(caution.A{Left: px(0), CenterY: px(0)})
	f.head.stateBox = caution.Panel().Height(18).Kids(f.head.stateLabel)
	f.head.sub = caution.Label("").FontSize(12).Color("$inkFaint")
	f.picks.mode = caution.Panel().Height(22)
	f.showMode(snap.Meta.Mode)
	f.loadAllowedModes()

	f.head.icon = newMark(f.v.set, f.v.later(), stateIcon(snap.State), 16, "$stWork")
	f.picks.agent = caution.Panel().Height(20)
	f.picks.effort = caution.Panel().Height(22)
	f.showAgent(snap)
	f.chg = newChangesPane(f)
	f.finish = caution.Panel().Height(28).Width(0).Clips().Radius(7).Bg("$panelAlt").Border("$edgeSoft", 1)
	f.loadFinish()
	f.term = newTermPane(f)
	f.web = newBrowserPane(f)
	f.flags = newFlagRow()
	f.op = newOpSlot(12, 20)
	f.memory.node = caution.Panel().Dock("top").Height(0).Bg("$panelAlt").Clips()
	f.find = newFindBar(f)
	f.head.titleRow = f.op.after(f.head.title)
	f.head.row = caution.HStack().Gap(headRowGap).Align("center").Kids(f.head.icon.box, f.head.titleRow, f.picks.agent, f.head.stateBox, f.flags.box)
	f.head.ends = caution.HStack().Gap(headEndGap).Align("center").Anchor(caution.A{Right: px(headEdge), CenterY: px(0)}).Kids(f.headEnds()...)
	f.head.node = caution.VStack().Gap(3).Clips().Context(f.v.sessionMenu(a)...).Kids(f.head.row, f.head.sub)
	f.head.back = caution.HStack().Gap(8).Align("center").Anchor(caution.A{Left: px(headEdge), CenterY: px(0)}).Kids(
		iconButton(icBack, "All sessions (Esc)", f.v.closeFocus))
	f.head.top = caution.Panel().Dock("top").Height(56).Bg("$titlebar").Kids(
		f.head.back,
		f.head.node,
		f.head.ends,
	)
	f.fitHead()

	f.feed = caution.VStack().Pad(28).Align("stretch")
	f.prompt.node = caution.VStack().Gap(16).Align("stretch")
	f.scroll = caution.Scroll().StickBottom().NoFade().Kids(
		caution.VStack().Align("stretch").Anchor(caution.A{Left: px(0), Right: px(0), Top: px(0)}).Kids(f.feed, f.prompt.node))

	f.card = caution.Panel().Dock("bottom").Height(0).Bg("$needBg").Clips()
	f.work.node = caution.Panel().Dock("bottom").Height(0).Bg("$panelAlt").Clips()
	f.pins.node = caution.Panel().Dock("bottom").Bg("$panelAlt").NoFade()

	f.activity = caution.Label("").FontSize(12).Mono().Color("$inkDim").
		Anchor(caution.A{Left: px(0), Right: px(0), CenterY: px(0)})
	f.activityThinking.n = f.activity
	f.clock = caution.Label("").FontSize(12).Color("$inkFaint")
	actBox := caution.Panel().Grow(1).Height(30).Clips().Kids(f.activity)
	f.busy = newBusy(f, actBox)
	f.statusBar = caution.Panel().Dock("bottom").Height(30).Bg("$panelAlt").Clips().Kids(
		caution.HStack().Gap(20).Align("center").Anchor(caution.A{Left: px(24), Right: px(24), CenterY: px(0)}).Kids(
			actBox,
			hints([][2]string{{"Esc", "leave the message box"}, {"J K", "switch"}, {"Esc Esc", "all sessions"}}), f.clock))

	draft := f.v.hub.Draft(a)
	f.composer, f.reused = f.v.composerFor(a, draft.Text)
	f.composer.Placeholder(f.hint()).Rows(2).MaxRows(4).EnterSends().
		Anchor(caution.A{Left: px(20), Right: px(120), Top: px(14), Bottom: px(14)})
	f.mention = newMentions(f)
	f.composer.OnInput(func(s string) {
		f.say("")
		f.mention.input(s)
		f.keepDraft()
	})
	f.composer.OnTab(f.mention.tab)
	f.composer.OnSubmit(f.submit)
	f.composer.OnLargePaste(f.v.largePaste(a))
	if f.sharesBar() {
		f.tray = f.v.cmdTray
		f.tray.box.Bg("$panel")
	} else {
		f.tray = newTray(f.v, "$panel")
		f.tray.imgs = draft.Images
		f.tray.draw()
	}
	f.tray.onChange = f.keepDraft
	f.note = caution.Label("").FontSize(12).Color("$stNeed").Anchor(caution.A{Left: px(24), Right: px(24), CenterY: px(0)})
	f.noteBar = caution.Panel().Dock("bottom").Height(0).Bg("$panel").Clips().Kids(f.note)
	f.pop = newPopEditor(f.v, f.composer)
	compose := caution.Panel().Dock("bottom").Height(81).Bg("$panel").Kids(
		f.pop.btn.Anchor(caution.A{Right: px(20 + 84 - popBtn), Top: px(14)}),
		caution.Button("Send").Primary().Width(84).Anchor(caution.A{Right: px(20), Bottom: px(14)}).
			OnClick(func() { f.send(valueOf(f.composer)) }),
	)
	f.composer.OnHeight(func(h float64) { compose.Height(h + 28) })
	f.composeBar = compose
	if f.archived {
		compose = caution.Panel().Dock("bottom").Height(56).Bg("$panel").Kids(
			caution.Label("This session is archived. Restore it to send it a message.").FontSize(13).Color("$inkDim").
				Anchor(caution.A{Left: px(24), Right: px(24), CenterY: px(0)}))
	}

	dock := caution.Dock().Anchor(fill()).Kids(
		f.head.top,
		caution.Panel().Dock("top").Height(1).Bg("$edgeSoft"),
		f.memory.node,
		f.find.box,
		compose,
		f.tray.box,
		f.mention.panel,
		f.noteBar,
		caution.Panel().Dock("bottom").Height(1).Bg("$edgeSoft"),
		f.statusBar,
		f.work.node,
		f.pins.node,
		f.card,
		f.scroll,
	)
	f.node = caution.Panel().Bg("$bg").Anchor(fill()).Kids(dock)
	f.pop.box, f.pop.parts, f.pop.dock, f.pop.host, f.pop.pane = compose, []caution.Node{f.tray.box, f.mention.panel, f.noteBar}, dock, f.node, f.node
	f.pop.top = propH(f.head.top) + 1
	f.pop.foot = func() float64 { return propH(f.statusBar) + 1 }
}

func (f *focusView) headEnds() []caution.Node {
	a := f.a
	if f.archived {
		return []caution.Node{f.chg.chip,
			caution.Button("Restore").Primary().Width(labelW("Restore", 13, 600) + 32).Tip("Put it back on the wall").OnClick(func() { go f.v.hub.Restore(a) }),
			caution.Button("Remove…").Width(labelW("Remove…", 13, 600) + 32).OnClick(func() { f.v.confirmRemove(a) }),
		}
	}
	ends := []caution.Node{
		f.v.reviewChip(a),
		f.chg.chip,
		f.finish,
		f.term.chip,
		f.web.chip,
		f.picks.effort,
		f.picks.mode,
		iconButton(icPause, withKey("Interrupt the turn", "interrupt"), a.Interrupt),
	}
	if a == f.v.hub.Dispatcher {
		return ends
	}
	return append(ends,
		iconButton(icArchive, "Archive…", func() { f.v.archiveSession(a) }),
		iconButton(icPower, "End session…", func() { f.v.confirmEnd(a) }),
	)
}

func (f *focusView) keepDraft() {
	if f.archived || f.editing != 0 {
		return
	}
	if f.sharesBar() {
		f.v.keepBarDraft()
		return
	}
	f.v.hub.SetDraft(f.a, Draft{Text: valueOf(f.composer), Images: f.tray.imgs})
}

func (f *focusView) restoreDraft() {
	if f.sharesBar() {
		f.composer.SetValueNow(f.v.hub.BarDraft().Text)
		return
	}
	f.composer.SetValueNow(f.v.hub.Draft(f.a).Text)
}

func (f *focusView) sharesBar() bool {
	return f.composer != nil && f.composer == f.v.cmd
}

func (f *focusView) release() {
	f.pop.collapse()
	switch {
	case f.sharesBar():
		f.v.dockBar()
	case f.v.boxes[f.a] == f.composer:
		f.v.parked().Add(f.composer)
	}
}

func (f *focusView) submit(s string) {
	if !f.mention.exact(s) && f.mention.tab(false, s, -1) {
		return
	}
	f.send(s)
}

func (f *focusView) send(text string) {
	if f.editing != 0 {
		f.pop.collapse()
		f.saveEdit(text)
		return
	}
	if strings.TrimSpace(text) == "" && len(f.tray.imgs) == 0 {
		return
	}
	f.composer.ClearValue()
	f.pop.collapse()
	f.mention.input("")
	f.keepDraft()
	if w := strings.Fields(text); len(w) > 0 && w[0] == "/clear" && f.a != f.v.hub.Dispatcher {
		f.say("/clear is only available in the dispatcher.")
		return
	}
	f.say("")
	f.dropNew()
	imgs := f.tray.take()
	go f.a.SendImages(text, imgs)
}

func (f *focusView) edit(id int) {
	var text string
	var ok bool
	if f.editing != 0 && f.editing != id {
		text, ok = f.a.SwitchEdit(f.editing, id)
		if !ok {
			f.editing = 0
			f.restoreDraft()
			return
		}
	} else {
		f.keepDraft()
		text, ok = f.a.BeginEdit(id)
		if !ok {
			return
		}
	}
	f.editing = id
	f.composer.SetValueNow(text)
	f.composer.Focus()
	f.say("Editing a pending message. Enter saves it, Esc cancels.")
}

func (f *focusView) editNewest() {
	if q := f.a.Status().Queued; len(q) > 0 {
		f.edit(q[len(q)-1].ID)
	}
}

func (f *focusView) saveEdit(text string) {
	id := f.editing
	f.editing = 0
	f.restoreDraft()
	f.say("")
	go f.a.EndEdit(id, text, true)
}

func (f *focusView) cancelEdit() {
	if f.editing == 0 {
		return
	}
	id := f.editing
	f.editing = 0
	f.restoreDraft()
	f.say("")
	go f.a.EndEdit(id, "", false)
}

func (f *focusView) sendNow() {
	text := valueOf(f.composer)
	if f.editing != 0 {
		id := f.editing
		f.editing = 0
		f.restoreDraft()
		f.say("")
		go func() {
			f.a.EndEdit(id, text, true)
			f.a.SendNow("")
		}()
		return
	}
	f.composer.ClearValue()
	f.mention.input("")
	f.say("")
	f.dropNew()
	imgs := f.tray.take()
	f.keepDraft()
	go f.a.SendNowImages(text, imgs)
}

func queuedNote(st State) string {
	switch st {
	case Working, Starting:
		return "Not delivered yet. It reaches the agent when this turn ends."
	case NeedsYou:
		return "Not delivered yet. It reaches the agent when this turn ends, or with your next message."
	case Failed, Ended, Interrupted, Waiting:
		return "Not delivered yet. It goes with your next message, or press Send now."
	}
	return "Not delivered yet. It goes when you finish editing."
}

func (f *focusView) showQueued(qs []Queued, st State) {
	key := fmt.Sprint(qs, queuedNote(st))
	if key == f.queued {
		return
	}
	f.queued = key
	if f.editing != 0 && !slices.ContainsFunc(qs, func(q Queued) bool { return q.ID == f.editing }) {
		f.editing = 0
		f.say("")
	}
	f.prompt.node.Clear()
	f.prompt.node.Pad(map[bool]float64{true: 0, false: 28}[len(qs) == 0])
	for _, q := range qs {
		id := q.ID
		who, text := "You", q.Text
		switch q.From {
		case "dispatcher":
			who = "Dispatcher"
		case "switchboard":
			who, text = "Switchboard", strings.TrimSpace(strings.TrimPrefix(text, "[switchboard]"))
		case "widget":
			text = widget.EventLabel(q.Text)
		default:
			if strings.HasPrefix(q.From, "script:") {
				who = "Script"
			} else if strings.HasPrefix(q.From, sessionOrigin) {
				who = "Session"
			}
		}
		var actions *caution.StackNode
		status, note := "Pending", queuedNote(st)
		if q.Sending {
			status, note = "Sending", "Waiting for Codex to confirm delivery."
			actions = caution.HStack()
		} else if q.From == "widget" {
			actions = caution.HStack().Gap(6).Align("center").Kids(
				caution.Button("Clear").Tip("Drop it; the widget can be answered again").OnClick(func() { go f.a.ClearQueued(id) }),
				caution.Button("Send now").Tip(withKey("Interrupt the turn and deliver pending messages now", "sendNow")).OnClick(func() { go f.a.SendNow("") }))
		} else if q.Editing {
			actions = caution.HStack().Gap(6).Align("center").Kids(
				caution.Label("Editing in the message box").FontSize(12).Color("$inkFaint"),
				caution.Button("Cancel").Tip("Keep the original text (Esc)").OnClick(f.cancelEdit))
		} else {
			actions = caution.HStack().Gap(6).Align("center").Kids(
				caution.Button("Edit").Tip("Change it before it is delivered"+editHint()).OnClick(func() { f.edit(id) }),
				caution.Button("Clear").Tip("Drop it without delivering it").OnClick(func() { go f.a.ClearQueued(id) }),
				caution.Button("Send now").Tip(withKey("Interrupt the turn and deliver pending messages now", "sendNow")).OnClick(func() { go f.a.SendNow("") }))
		}
		content := caution.VStack().Gap(8).Grow(1).Align("stretch")
		if len(q.Images) > 0 {
			content.Add(thumbs(q.Images))
		}
		f.prompt.node.Add(caution.HStack().Gap(12).Kids(
			caution.VStack().Gap(3).Width(72).Kids(
				caution.Label(who).FontSize(12).Weight(600).Color("$inkDim"),
				caution.Label(status).FontSize(11).Weight(600).Color("$stNeed")),
			content.Kids(
				caution.RichText(caution.Span{Text: text}).FontSize(14).Color("$inkDim").Selectable(),
				caution.Label(note).FontSize(12).Color("$inkFaint"),
				actions),
		))
	}
}

func (f *focusView) say(text string) {
	f.note.SetText(text)
	f.noteBar.Height(map[bool]float64{true: 0, false: 28}[text == ""])
}

func (f *focusView) update(s Snapshot) {
	tok := "$" + stateToken(s.State)
	f.head.title.SetText(s.Meta.Title)
	f.head.titleText = s.Meta.Title
	f.head.stateLabel.SetText(s.State.String()).Color(tok)
	if s.State == Background {
		f.head.stateLabel.SetText(waitingOn(s.Subs))
	}
	f.subsOK = subsViewable(s.Meta)
	f.showStateHit(s)
	f.head.icon.set(f.v.set, stateIcon(s.State), tok)
	where := shortPathOn(s.Meta.Host, s.Meta.Cwd)
	if h := tileHost(s.Meta); h != "" {
		where = h + ": " + where
	}
	if s.Branch != "" {
		where += "  ·  " + s.Branch
	}
	if s.Meta.Goal != "" {
		where = s.Meta.Goal + "  ·  " + where
	}
	f.head.sub.SetText(where)
	if f.a != f.v.hub.Dispatcher {
		f.op.show(f.v, s.Meta.Operator)
		f.loadMemory(s)
	}
	f.flagList = f.v.hub.sessionFlags(f.a, s.Status, false)
	f.showAgent(s.Status)
	f.showMode(s.Meta.Mode)
	f.fitHead()
	f.turnFrom, f.cost = s.TurnFrom, shownCost(s.Status)
	f.ctxUsed, f.ctxWindow = s.CtxUsed, s.CtxWindow

	act := s.Activity
	switch {
	case f.archived:
		act = "Archived " + agoLabel(s.Meta.Archived, time.Now()) + ". Restore puts it back on the wall."
	case s.State == Failed:
		act = driver.OneLine(s.Err)
	case act == "" && s.State == Done:
		act = stateWords["done"]
	case s.State == Background:
		act = waitingOn(s.Subs) + ". Each one wakes it when it finishes; a message reaches it now."
	case s.State == Interrupted && s.Meta.Last == "background":
		act = "Its background work stopped when Switchboard quit. Sending a message picks it up again."
	case s.State == Interrupted:
		act = "Switchboard quit in the middle of its turn. Sending a message picks it up again."
	case s.State == Waiting:
		act = stateWords["wait"] + ", resumes " + resumeLabel(s.Meta.ResumeAt, clock()) + ". Sending a message resumes it now."
	case act == "" && s.State == Ended:
		act = "The session ended. Sending a message picks the conversation up again."
	case s.State == NeedsYou:
		act = "Waiting for you"
	}
	f.activity.SetText(act)
	f.activityThinking.set(f.v.set, act, 12, true, thinking(s.Status))
	f.busy.set(s.Status)
	f.activity.Color(map[bool]string{true: tok, false: "$inkDim"}[s.State == NeedsYou || s.State == Failed || s.State == Interrupted || s.State == Waiting || s.State == Background])
	f.showWork(s.Subs)
	f.syncPins(s.Pins)
	f.syncFeed(s)
	f.keepSeen(s.Entries)
	f.markRestores(s.Meta.Checkpoints)

	f.showQueued(s.Queued, s.State)

	key := ""
	if len(s.Pending) > 0 {
		key = s.Pending[0].ReqID
	}
	if s.State != f.state || key != f.prompt.key {
		f.state = s.State
		f.prompt.key = key
		f.buildCard(s)
		f.restyle()
		if s.State == NeedsYou {
			f.statusBar.Height(0)
		} else {
			f.statusBar.Height(30)
		}
	}
	f.tickClock()
}

func (f *focusView) syncFeed(s Snapshot) {
	if f.opened && s.Cleared != f.cleared {
		f.newLine, f.newAt = nil, -1
	}
	if !f.opened || s.Cleared != f.cleared {
		f.opened, f.cleared = true, s.Cleared
		f.startFeed(s.Entries)
	}
	for i, e := range s.Entries {
		if i >= len(f.shown) {
			f.shown = append(f.shown, f.addEntry(s.Entries, i))
			continue
		}
		if f.shown[i].built() && f.shown[i].rev != e.Rev {
			f.refreshEntry(&f.shown[i], e)
		}
	}
	if f.find != nil {
		f.find.refresh()
	}
}

func (sh *shown) built() bool { return sh.body != nil }

func runStart(es []Entry, i int) int {
	i = max(i, 0)
	for i > 0 && es[i].Kind == EntryTool && es[i-1].Kind == EntryTool {
		i--
	}
	return i
}

func (f *focusView) startFeed(es []Entry) {
	f.feed.Clear()
	f.more = caution.VStack().Align("stretch")
	f.list = caution.VStack().Gap(16).Align("stretch")
	f.from = runStart(es, len(es)-openWindow)
	f.shown, f.run, f.asks, f.chunks = make([]shown, f.from), nil, nil, nil
	for hi := f.from; hi > 0; {
		lo := runStart(es, hi-earlierStep)
		f.chunks = append(f.chunks, chunk{node: caution.VStack().Gap(16).Align("stretch"), lo: lo, hi: hi})
		hi = lo
	}
	slices.Reverse(f.chunks)
	f.feed.Add(f.more)
	for _, c := range f.chunks {
		f.feed.Add(c.node)
	}
	f.feed.Add(f.list)
	f.drawMore()
}

func (f *focusView) topChunk() int {
	k := 0
	for k < len(f.chunks) && !f.chunks[k].built {
		k++
	}
	return k - 1
}

func (f *focusView) drawMore() {
	f.more.Clear()
	if top := f.topChunk(); top >= 0 {
		c := f.chunks[top]
		label := fmt.Sprintf("Show %d earlier", c.hi-c.lo)
		f.more.Kids(
			caution.HStack().Kids(caution.Button(label).Tip(fmt.Sprintf("%d earlier entries are not shown", c.hi)).OnClick(f.showEarlier)),
			caution.Panel().Height(16))
	}
	for k := range f.chunks {
		f.drawGap(k)
	}
}

func (f *focusView) drawGap(k int) {
	c := &f.chunks[k]
	if !c.built {
		return
	}
	var want gapCounts
	last := k
	for j := k + 1; j < len(f.chunks) && !f.chunks[j].built; j++ {
		want.hidden += f.chunks[j].hi - f.chunks[j].lo
		last = j
	}
	if last > k {
		want.next = f.chunks[k+1].hi - f.chunks[k+1].lo
	}
	if last > k+1 {
		want.prev = f.chunks[last].hi - f.chunks[last].lo
	}
	if want == c.counts {
		return
	}
	c.counts = want
	c.gap.Clear()
	if want.next > 0 {
		row := caution.HStack().Gap(8).Kids(caution.Button(fmt.Sprintf("Show %d later", want.next)).
			Tip(fmt.Sprintf("%d later entries are not shown", want.hidden)).OnClick(func() { f.showChunk(k + 1) }))
		if want.prev > 0 {
			row.Add(caution.Button(fmt.Sprintf("Show %d earlier", want.prev)).
				Tip(fmt.Sprintf("%d earlier entries are not shown", want.hidden)).OnClick(func() { f.showBefore(k) }))
		}
		c.gap.Add(row)
	}
	c.gap.Add(caution.Panel().Height(16))
}

func (f *focusView) showBefore(k int) {
	j := k + 1
	for j+1 < len(f.chunks) && !f.chunks[j+1].built {
		j++
	}
	if end := f.showChunk(j); end != nil {
		end.Reveal()
	}
}

func (f *focusView) showEarlier() {
	if end := f.showChunk(f.topChunk()); end != nil {
		end.Reveal()
	}
}

func (f *focusView) showEntry(i int) {
	if i >= f.from || i >= len(f.shown) || f.shown[i].built() {
		return
	}
	f.showChunk(slices.IndexFunc(f.chunks, func(c chunk) bool { return c.hi > i }))
}

func (f *focusView) showChunk(k int) *caution.StackNode {
	if k < 0 || k >= len(f.chunks) || f.chunks[k].built {
		return nil
	}
	snap := f.a.Snapshot()
	c := &f.chunks[k]
	if snap.Cleared != f.cleared || c.hi > len(snap.Entries) {
		return nil
	}
	recent, run := f.list, f.run
	f.list, f.run = c.node, nil
	for i := c.lo; i < c.hi; i++ {
		f.shown[i] = f.addEntry(snap.Entries, i)
	}
	if f.run != nil {
		f.fold(f.run)
	}
	f.list, f.run = recent, run
	c.gap = caution.VStack().Gap(0).Align("stretch").Kids(caution.Panel().Height(16))
	c.node.Add(c.gap)
	c.built = true
	if c.hi == f.from {
		for j := k; j >= 0 && f.chunks[j].built; j-- {
			f.from = f.chunks[j].lo
		}
	}
	f.drawMore()
	f.markRestores(snap.Meta.Checkpoints)
	return c.gap
}

func (f *focusView) markRestores(cps []string) {
	for k := range f.asks {
		u := &f.asks[k]
		if u.done || u.n < 0 || u.n >= len(cps) {
			continue
		}
		u.done = true
		if cps[u.n] == "" {
			continue
		}
		n, text := u.n, u.text
		u.row.Add(caution.Panel().Width(28).Height(20).Kids(
			icon(icRetry, 13, "$inkFaint").Anchor(caution.A{CenterX: px(0), CenterY: px(0)}),
			caution.Glass().HoverFill("$hover").Anchor(fill()).Tip("Restore files to before this message").
				OnPick(func(_, _ float64, _ caution.Node) { f.confirmRestore(n, text) }),
		))
	}
}

const (
	maxBackgroundRowsBeforeCollapse = 4
	collapsedBackgroundRows         = 3
	maxExpandedBackgroundRows       = 8
)

func (f *focusView) showWork(subs []driver.Sub) {
	shape := slices.Clone(subs)
	for i := range shape {
		shape[i].Activity = ""
	}
	key := fmt.Sprint(f.work.expanded, shape)
	shown := backgroundRowsShown(subs, f.work.expanded)
	if key == f.work.key {
		for i, s := range shown {
			f.work.steps[i].SetText(workStep(s))
		}
		return
	}
	f.work.key = key
	f.work.node.Clear()
	f.work.timers, f.work.steps, f.work.summary = nil, nil, nil
	if len(subs) == 0 {
		f.work.expanded = false
		f.work.node.Height(0)
		return
	}
	rows := caution.VStack().Gap(4).Align("stretch")
	for _, s := range shown {
		rows.Add(f.workRow(s))
	}
	edge := caution.Panel().Height(1).Bg("$edgeSoft").Anchor(caution.A{Left: px(0), Right: px(0), Top: px(0)})
	if len(subs) <= maxBackgroundRowsBeforeCollapse {
		f.work.node.Kids(edge, rows.Anchor(caution.A{Left: px(24), Right: px(24), Top: px(8)}))
		f.work.node.Height(16 + 24*float64(len(subs)))
		return
	}
	f.work.countText, f.work.longestSince = workCounts(subs), subs[0].Start
	for _, s := range subs {
		if s.Start.Before(f.work.longestSince) {
			f.work.longestSince = s.Start
		}
	}
	f.work.summary = caution.Label(f.backgroundSummaryText(time.Now())).FontSize(12).Weight(600).Color("$ink")
	label, tip := fmt.Sprintf("Show all %d", len(subs)), "List every one"
	if f.work.expanded {
		label, tip = "Show fewer", fmt.Sprintf("Show the %d running longest", collapsedBackgroundRows)
	}
	head := caution.HStack().Gap(10).Align("center").Height(28).Anchor(caution.A{Left: px(24), Right: px(24), Top: px(6)}).Kids(
		f.work.summary,
		caution.Panel().Grow(1),
		caution.Button(label).Tip(tip).OnClick(func() {
			f.work.expanded = !f.work.expanded
			f.showWork(f.a.Status().Subs)
		}),
	)
	h := 24*float64(len(shown)) - 4
	var body caution.Node = rows.Anchor(caution.A{Left: px(24), Right: px(24), Top: px(40)})
	if f.work.expanded && len(shown) > maxExpandedBackgroundRows {
		h = 24*maxExpandedBackgroundRows + 10
		body = caution.Scroll().Anchor(caution.A{Left: px(0), Right: px(0), Top: px(40)}).Height(h).Kids(
			rows.Anchor(caution.A{Left: px(24), Right: px(24), Top: px(0)}))
	}
	f.work.node.Kids(edge, head, body)
	f.work.node.Height(40 + h + 10)
}

func backgroundRowsShown(subs []driver.Sub, open bool) []driver.Sub {
	if open || len(subs) <= maxBackgroundRowsBeforeCollapse {
		return subs
	}
	order := make([]int, len(subs))
	for i := range order {
		order[i] = i
	}
	slices.SortStableFunc(order, func(a, b int) int { return subs[a].Start.Compare(subs[b].Start) })
	order = order[:collapsedBackgroundRows]
	slices.Sort(order)
	out := make([]driver.Sub, 0, collapsedBackgroundRows)
	for _, i := range order {
		out = append(out, subs[i])
	}
	return out
}

func (f *focusView) backgroundSummaryText(now time.Time) string {
	return f.work.countText + " running, longest " + elapsed(now.Sub(f.work.longestSince))
}

func (f *focusView) workRow(s driver.Sub) *caution.PanelNode {
	color, kind := "$stWork", "Helper"
	if s.BG {
		color, kind = "$stBg", map[string]string{"agent": "Agent", "command": "Command", "monitor": "Monitor"}[s.Kind]
	}
	step := caution.Label(workStep(s)).FontSize(12).Mono().Color("$inkDim").Anchor(caution.A{Left: px(0), Right: px(0), CenterY: px(0)})
	f.work.steps = append(f.work.steps, step)
	timer := caution.Label(elapsed(time.Since(s.Start))).FontSize(12).Color("$inkFaint")
	f.work.timers = append(f.work.timers, workTimer{s.Start, timer})
	line := caution.HStack().Gap(10).Align("center").Height(20).Anchor(fill()).Kids(
		caution.Label(kind).FontSize(11).Weight(650).Color(color).Width(64),
		caution.Label(clip(s.Desc, 60)).FontSize(12).Color("$ink"),
		caution.Panel().Grow(1).Height(20).Clips().Kids(step),
		timer,
	)
	row := caution.Panel().Height(20).Kids(line)
	if f.subsOK {
		row.Add(caution.Glass().HoverFill("$hover").Anchor(fill()).Tip("Open it").
			OnPick(func(_, _ float64, _ caution.Node) { f.openSub(s) }))
	}
	return row
}

func (f *focusView) showStateHit(s Snapshot) {
	text := s.State.String()
	if s.State == Background {
		text = waitingOn(s.Subs)
	}
	f.head.stateText = text
	hit := s.State == Background && len(s.Subs) > 0 && f.subsOK
	if hit == f.head.stateHit {
		return
	}
	f.head.stateHit = hit
	f.head.stateBox.Clear()
	f.head.stateBox.Add(f.head.stateLabel)
	if hit {
		f.head.stateBox.Add(caution.Glass().HoverFill("$hover").Anchor(fill()).Tip("Show what it is doing").
			OnPick(func(_, _ float64, _ caution.Node) { f.v.openSubs(f.a, "") }))
	}
}

func workStep(s driver.Sub) string {
	if s.Activity == "" {
		return ""
	}
	return plainActivity(s.Activity)
}

func (sh *shown) tickTimer() {
	if sh.timer == nil || sh.start.IsZero() {
		return
	}
	switch {
	case sh.end.IsZero():
		sh.timer.SetText(elapsed(time.Since(sh.start)))
	case sh.end.Sub(sh.start) >= 3*time.Second:
		sh.timer.SetText(elapsed(sh.end.Sub(sh.start)))
	default:
		sh.timer.SetText("")
	}
}

func toolName(t string) string {
	if strings.HasPrefix(t, "mcp__") {
		if i := strings.LastIndex(t, "__"); i > 4 {
			t = t[i+2:]
		}
	}
	if textW(t, 12, false) <= 58 {
		return t
	}
	r := []rune(t)
	for len(r) > 2 && textW(string(r)+"…", 12, false) > 58 {
		r = r[:len(r)-1]
	}
	return string(r) + "…"
}

func (f *focusView) tickRows(lo, hi int, now time.Time) {
	for i := lo; i < hi; i++ {
		f.shown[i].stampTip(now)
		if f.shown[i].end.IsZero() {
			f.shown[i].tickTimer()
		}
	}
}

func (f *focusView) tickClock() {
	now := time.Now()
	for _, c := range f.chunks {
		if c.built && c.lo < f.from {
			f.tickRows(c.lo, c.hi, now)
		}
	}
	f.tickRows(min(f.from, len(f.shown)), len(f.shown), now)
	for _, w := range f.work.timers {
		w.label.SetText(elapsed(time.Since(w.start)))
	}
	if f.work.summary != nil {
		f.work.summary.SetText(f.backgroundSummaryText(now))
	}
	var parts []string
	if (f.state == Working || f.state == Starting || f.state == NeedsYou) && !f.turnFrom.IsZero() {
		parts = append(parts, elapsed(time.Since(f.turnFrom)))
	}
	if c := ctxText(f.ctxUsed, f.ctxWindow); c != "" {
		parts = append(parts, c)
	}
	if f.cost != "" {
		parts = append(parts, f.cost)
	}
	f.clock.SetText(strings.Join(parts, "  ·  "))
}

type toolRun struct {
	node, body     *caution.StackNode
	head           *caution.PanelNode
	headL          *caution.LabelNode
	tools          []string
	failed, folded bool
}

func (f *focusView) addEntry(es []Entry, i int) shown {
	e := es[i]
	if e.Kind == EntryTool {
		return f.addTool(e, i)
	}
	if f.run != nil {
		f.fold(f.run)
		f.run = nil
	}
	if e.Kind == EntryWidget {
		return f.addWidget(e, i)
	}
	gutter := caution.Label("").FontSize(12).Weight(600).Width(72)
	body := caution.VStack().Gap(4).Grow(1).Align("stretch")
	f.newBefore(i)
	switch e.Kind {
	case EntryUser:
		text := e.Text
		switch {
		case e.From == "switchboard":
			gutter.SetText("Switchboard").Color("$inkFaint").Weight(400)
			text = strings.TrimSpace(strings.TrimPrefix(text, "[switchboard]"))
		case e.From == "dispatcher":
			gutter.SetText("Dispatcher").Color("$accent")
		case e.From == "parent":
			gutter.SetText("Parent").Color("$inkDim")
		case strings.HasPrefix(e.From, "script:"):
			gutter.SetText("Script").Color("$inkDim").Tip("Sent by your script " + strings.TrimPrefix(e.From, "script:"))
		case strings.HasPrefix(e.From, sessionOrigin):
			gutter.SetText("Session").Color("$inkDim").Tip("Sent by session " + strings.TrimPrefix(e.From, sessionOrigin))
		default:
			gutter.SetText("You").Color("$accent")
		}
		if len(e.Images) > 0 {
			body.Add(thumbs(e.Images))
		}
		var txt *caution.RichTextNode
		if text != "" && e.From == "switchboard" {
			txt = caution.RichText(caution.Span{Text: text}).FontSize(12).Color("$inkDim").Selectable()
			body.Add(txt)
		} else if text != "" {
			txt = caution.RichText(caution.Span{Text: text}).FontSize(14).Selectable()
			body.Add(txt)
			if orig := f.a.rewriteOf(e.Text); orig != "" {
				body.Add(rewrittenMark(f.v, orig))
			}
		}
		row := caution.HStack().Gap(12).Kids(gutter, body)
		f.copyMenus(row, text, []caution.Span{{Text: text}})
		f.list.Add(row)
		f.asks = append(f.asks, userRow{row: row, text: e.Text, n: sendIndex(es, i)})
		sh := shown{rev: e.Rev, gutter: gutter, body: body, at: e.At}
		if txt != nil {
			sh.text, sh.spans = txt, []caution.Span{{Text: text}}
		}
		return sh
	case EntryNote:
		gutter.SetText("")
		body.Add(caution.Label(e.Text).FontSize(12).Italic().Color("$inkFaint"))
	case EntryAssistant:
		gutter.SetText(f.name()).Color("$ink")
		fl := f.fileLinker()
		unsure := fl.unsure()
		spans := fl.markdown(e.Text)
		txt := linkText(spans, f.v.openLink).FontSize(14).Selectable()
		body.Add(txt)
		row := caution.HStack().Gap(12).Kids(gutter, body)
		f.copyMenus(row, e.Text, spans)
		f.list.Add(row)
		sh := shown{rev: e.Rev, gutter: gutter, body: body, at: e.At, text: txt, spans: spans}
		if fl.unsure() != unsure {
			sh.unlinked = e.Text
		}
		return sh
	case EntryError:
		gutter.SetText("Error").Color("$stFail")
		spans := []caution.Span{{Text: e.Text, Mono: true}}
		txt := caution.RichText(spans...).FontSize(13).Color("$stFail").Selectable()
		body.Add(txt)
		row := caution.HStack().Gap(12).Kids(gutter, body)
		f.copyMenus(row, e.Text, spans)
		f.list.Add(row)
		return shown{rev: e.Rev, gutter: gutter, body: body, at: e.At, text: txt, spans: spans}
	}
	f.list.Add(caution.HStack().Gap(12).Kids(gutter, body))
	return shown{rev: e.Rev, gutter: gutter, body: body}
}

func (f *focusView) confirmRestore(n int, text string) {
	v, a := f.v, f.a
	errL := caution.Label("").FontSize(12).Color("$stFail")
	v.showDialog(caution.Dialog("Restore files?").CardSize(480, 200).Kids(
		caution.Label("Puts every file in "+shortPathOn(a.meta().Host, a.meta().Cwd)+" back to how it was just before “"+clip(driver.OneLine(text), 60)+
			"”. Changes made after that, by the agent or by you, are lost. The conversation stays, and the agent is told on your next message.").
			FontSize(13).Color("$inkDim").Wrap().Anchor(caution.A{Left: px(20), Right: px(20), Top: px(16)}),
		errL.Anchor(caution.A{Left: px(20), Right: px(200), Bottom: px(26)}),
		caution.HStack().Gap(8).Anchor(caution.A{Right: px(20), Bottom: px(20)}).Kids(
			caution.Button("Cancel").OnClick(v.closeDialog),
			caution.Button("Restore files").Primary().OnClick(func() {
				errL.SetText("Restoring…")
				go func() {
					err := a.Restore(n, text)
					v.s.Update(func() {
						if err != nil {
							errL.SetText(err.Error())
							return
						}
						v.closeDialog()
					})
				}()
			}),
		),
	))
}

func sendIndex(es []Entry, i int) int {
	n := 0
	for _, e := range es[:i] {
		if e.Kind == EntryUser && !e.joined {
			n++
		}
	}
	if es[i].joined {
		n--
	}
	return n
}

func (f *focusView) addTool(e Entry, idx int) shown {
	if f.run == nil {
		r := &toolRun{}
		r.body = caution.VStack().Gap(2).Align("stretch")
		r.headL = caution.Label("").FontSize(12).Color("$inkDim").Anchor(caution.A{Left: px(18), Right: px(0), CenterY: px(0)})
		r.head = caution.Panel().Height(24).Kids(
			icon(icCheck, 12, "$stReady").Anchor(caution.A{Left: px(0), CenterY: px(0)}),
			r.headL,
			caution.Glass().HoverFill("$hover").Anchor(fill()).Tip("Show every step").
				OnPick(func(_, _ float64, _ caution.Node) { f.unfold(r) }),
		)
		r.node = caution.VStack().Gap(2).Align("stretch").Kids(r.body)
		f.list.Add(r.node)
		f.run = r
	}
	r := f.run
	r.tools = append(r.tools, e.Tool)
	text := cmp.Or(e.Text, e.Tool)
	mark := newMark(f.v.set, f.v.later(), icCircle, 12, "$inkFaint")
	name := caution.Label(toolName(e.Tool)).FontSize(12).Color("$inkFaint")
	timer := caution.Label("").FontSize(12).Color("$inkFaint")
	title := []caution.Span{{Text: toolTitle(e), Mono: true}}
	sum := caution.RichText(title...).FontSize(12).Color("$inkDim").ClickThrough().SingleLine().Clips()
	stat := caution.RichText().FontSize(11).Width(0)
	hit := caution.Glass().HoverFill("$hover").Anchor(fill()).Tip("Show the output").
		OnPick(func(_, _ float64, _ caution.Node) { f.toggle(idx) })
	var row *caution.PanelNode
	if (e.Tool == "Agent" || e.Tool == "Task") && e.ID != "" && f.subsOK {
		s := driver.Sub{ID: e.ID, Kind: "agent", Desc: text, BG: e.BG}
		hit = caution.Glass().HoverFill("$hover").Anchor(fill()).Tip("Open this sub-agent").
			OnPick(func(_, _ float64, _ caution.Node) { f.openSub(s) })
	}
	row = caution.Panel().Height(22).Kids(
		mark.box.Anchor(caution.A{Left: px(-2), CenterY: px(0)}),
		name.Anchor(caution.A{Left: px(20), CenterY: px(0)}),
		sum.Anchor(caution.A{Left: px(84), Right: px(60), CenterY: px(0)}),
		stat.Anchor(caution.A{Right: px(60), CenterY: px(0)}),
		timer.Anchor(caution.A{Right: px(0), CenterY: px(0)}),
		hit,
	)
	slot := caution.VStack().Align("stretch")
	r.body.Add(caution.VStack().Gap(4).Align("stretch").Kids(row, slot))
	sh := shown{rev: e.Rev, gutter: name, body: slot, mark: mark, timer: timer, run: r, sum: sum, stat: stat, hit: hit, text: sum, spans: title}
	f.refreshEntry(&sh, e)
	return sh
}

func (f *focusView) fold(r *toolRun) {
	if len(r.tools) < 3 || r.failed || r.folded {
		return
	}
	seen := map[string]bool{}
	var kinds []string
	for _, t := range r.tools {
		if !seen[t] {
			seen[t] = true
			kinds = append(kinds, t)
		}
	}
	r.headL.SetText(fmt.Sprintf("%d steps  ·  %s  ›", len(r.tools), strings.Join(kinds, ", ")))
	r.body.Remove()
	r.node.Add(r.head)
	r.folded = true
}

func (f *focusView) unfold(r *toolRun) {
	if !r.folded {
		return
	}
	r.head.Remove()
	r.node.Add(r.body)
	r.folded = false
}

func (f *focusView) refreshEntry(sh *shown, e Entry) {
	if e.Kind == EntryWidget && sh.wid != "" {
		f.refreshWidget(sh, e)
		return
	}
	sh.rev = e.Rev
	if e.Kind != EntryTool {
		return
	}
	sh.start, sh.end = e.Start, e.End
	sh.tickTimer()
	switch {
	case e.Failed:
		sh.gutter.Color("$stFail")
		sh.mark.set(f.v.set, icFail, "$stFail")
		if sh.run != nil {
			sh.run.failed = true
			f.unfold(sh.run)
		}
	case e.Detail != "" || e.Rev > 0:
		sh.mark.set(f.v.set, icCheck, "$stReady")
	default:
		sh.mark.set(f.v.set, icLoader, "$stWork")
	}
	f.showStat(sh, e)
	if sh.open && sh.isDiff {
		f.refreshDiff(sh, e)
	}
	if e.Failed && !sh.open && e.Detail != "" {
		f.showDetail(sh, e)
	}
}

func (f *focusView) showStat(sh *shown, e Entry) {
	if len(e.Diff) == 0 {
		return
	}
	added, deleted := diffTotals(e.Diff)
	notes := f.editNoteCount(e.Diff)
	w := textW(diffStat(added, deleted), 11, true) + noteSpansW(notes, 11) + 4
	sh.stat.SetSpans(append(statSpans(added, deleted), noteSpans(notes)...)...).Width(w)
	sh.sum.Anchor(caution.A{Left: px(84), Right: px(60 + w + 10), CenterY: px(0)})
	sh.hit.Tip("Show the change")
}

func diffTotals(ds []repo.FileDiff) (added, deleted int) {
	for _, d := range ds {
		added += d.Added
		deleted += d.Deleted
	}
	return added, deleted
}

func (f *focusView) showDiff(sh *shown, e Entry) *diffView {
	if f.a != f.v.hub.Dispatcher && f.host == nil {
		f.v.hub.ensureChanges(f.a)
	}
	lines, spots, more := inlineSpots(e.Diff, f.inlineNotes(e.Diff))
	dv := newDiffView()
	dv.still()
	dv.measure = func() (float64, float64) { return f.inlineW(), 1e6 }
	dv.onDismiss, dv.grow = f.dismissNote, true
	dv.onLink = f.v.openLink
	dv.setLines(lines, "")
	dv.setNotes(spots)
	dv.node.Height(dv.contentH()).Radius(6)
	box := caution.VStack().Gap(4).Align("stretch").Grow(1).Kids(dv.node)
	sh.dv = dv
	links := caution.HStack().Gap(4)
	if _, ok := f.v.hub.reviewFor(f.a); ok && f.chg != nil {
		links.Add(feedLink("Review", "Review this change", func() { f.reviewEdit(e, dv) }))
	}
	if more && f.chg != nil {
		path := e.Diff[0].Path
		links.Add(feedLink("Open in Changes", "See the whole change to "+driver.ShortPath(path), func() { f.chg.openAt(path) }))
	}
	if links.NumKids() > 0 {
		box.Add(links)
	}
	sh.detail = caution.HStack().Kids(caution.Panel().Width(76), box)
	sh.body.Add(sh.detail)
	sh.open, sh.isDiff = true, true
	return dv
}

func feedLink(label, tip string, run func()) *caution.PanelNode {
	return caution.Panel().Height(20).Width(labelW(label, 12, 0)+8).Kids(
		caution.Label(label).FontSize(12).Color("$accent").Anchor(caution.A{Left: px(4), Right: px(4), CenterY: px(0)}),
		caution.Glass().HoverFill("$hover").Anchor(fill()).Tip(tip).OnPick(func(_, _ float64, _ caution.Node) { run() }))
}

func (f *focusView) reviewEdit(e Entry, dv *diffView) {
	sel := dv.selection()
	if len(sel) == 0 {
		d := e.Diff[0]
		f.v.reviewLines(f.a, f.repoPath(d.Path), d.Lines, false)
		return
	}
	lo := min(dv.sel[0], dv.sel[1])
	for lo < len(dv.refs) && dv.refs[lo].src < 0 {
		lo++
	}
	d := e.Diff[inlineFileAt(e.Diff, dv.refs[min(lo, len(dv.refs)-1)].src)]
	f.v.reviewLines(f.a, f.repoPath(d.Path), sel, true)
}

func (f *focusView) repoPath(file string) string {
	if c, ok := f.v.hub.changesOf(f.a); ok && c.top != "" {
		if ps := diffPaths(c.top, f.a.meta().Cwd, file); len(ps) > 0 {
			return ps[0]
		}
	}
	return file
}

func inlineFileAt(ds []repo.FileDiff, src int) int {
	at := 0
	for i, d := range ds {
		if len(ds) > 1 {
			at++
		}
		at += len(d.Lines)
		if src < at {
			return i
		}
	}
	return len(ds) - 1
}

func (f *focusView) refreshDiff(sh *shown, e Entry) {
	if sh.dv == nil {
		sh.detail.Remove()
		f.showDiff(sh, e)
		return
	}
	lines, spots, _ := inlineSpots(e.Diff, f.inlineNotes(e.Diff))
	sh.dv.update(lines, "", spots)
}

func (f *focusView) dismissNote(id string) {
	f.a.DismissNote(id)
	f.v.changesReady(f.a)
}

func (f *focusView) inlineW() float64 {
	w, _ := f.v.s.Viewport()
	return w - sidebarWidth(float64(f.v.set.SidebarW)) - 2*28 - 76
}

func (f *focusView) toggle(i int) {
	if i >= len(f.shown) {
		return
	}
	sh := &f.shown[i]
	if sh.open {
		sh.detail.Remove()
		sh.open, sh.out, sh.outSpans, sh.dv = false, nil, nil, nil
		return
	}
	e, ok := f.a.entry(i)
	if !ok {
		return
	}
	if len(e.Diff) > 0 && !e.Failed {
		f.showDiff(sh, e)
		return
	}
	f.showDetail(sh, e)
	if f.find != nil && f.find.on {
		f.find.paint()
	}
}

func (f *focusView) showDetail(sh *shown, e Entry) {
	if e.Detail == "" {
		return
	}
	var spans []caution.Span
	for _, ln := range strings.Split(trimLines(e.Detail, 14, 1600), "\n") {
		c := "$inkDim"
		switch {
		case e.Failed:
			c = "$stFail"
		case strings.HasPrefix(ln, "+"):
			c = "$stReady"
		case strings.HasPrefix(ln, "-"):
			c = "$stFail"
		}
		spans = append(spans, caution.Span{Text: ln + "\n", Mono: true, Color: c})
	}
	sh.out, sh.outSpans = caution.RichText(spans...).FontSize(11).Selectable(), spans
	sh.detail = caution.HStack().Kids(caution.Panel().Width(76),
		caution.VStack().Pad(8).Align("stretch").Grow(1).Kids(sh.out))
	sh.body.Add(sh.detail)
	sh.open, sh.isDiff = true, false
}

func (f *focusView) buildCard(s Snapshot) {
	f.card.Clear()
	f.cmdCut = false
	if f.prompt.dialog != nil && f.v.dialog == f.prompt.dialog && (len(s.Pending) == 0 || s.Pending[0].ReqID != f.prompt.asked) {
		f.v.closeDialog()
	}
	if s.State == Waiting {
		f.waitCard(s)
		return
	}
	if s.State != NeedsYou || len(s.Pending) == 0 {
		f.card.Height(0)
		return
	}
	p := s.Pending[0]
	a := f.a
	if c := s.Meta.Cloud; c != nil {
		text, _ := statusLine(s.Status)
		f.card.Height(56).Kids(
			caution.Panel().Width(3).Bg("$stNeed").Anchor(caution.A{Left: px(0), Top: px(0), Bottom: px(0)}),
			caution.Label(clip(text, 110)).FontSize(13).Weight(600).Color("$stNeed").
				Anchor(caution.A{Left: px(24), Right: px(200), CenterY: px(0)}),
			caution.Button("Open on claude.ai").Primary().Tip("Only claude.ai can answer a cloud session's prompt").
				Anchor(caution.A{Right: px(20), CenterY: px(0)}).OnClick(func() { f.v.openWeb(c.URL) }),
		)
		return
	}
	if len(p.Questions) > 0 || p.Tool == "ExitPlanMode" {
		label := f.name() + " has a question."
		if p.Tool == "ExitPlanMode" {
			label = f.name() + " has a plan for you to review."
		}
		f.card.Height(56).Kids(
			caution.Label(label).FontSize(13).Weight(600).Color("$stNeed").
				Anchor(caution.A{Left: px(24), CenterY: px(0)}),
			caution.Button("Show").Primary().Anchor(caution.A{Right: px(20), CenterY: px(0)}).
				OnClick(func() { f.ask(p) }),
		)
		if f.prompt.asked != p.ReqID {
			f.ask(p)
		}
		return
	}
	detail := p.Summary
	if c, ok := p.Input["command"].(string); ok && p.Tool == "Bash" {
		detail = c
	}
	if _, _, c := approvalPreview(p); c != "" {
		detail = p.Summary + "\n\n" + c
	}
	labels := []string{denyLabel, allowLabel}
	if p.CanAlways {
		labels = append(labels, alwaysLabel)
	}
	if canAllowProject(f.a.meta(), p) {
		labels = append(labels, projectLabel)
	}
	buttonsW := float64(len(labels)-1) * 6
	for _, l := range labels {
		buttonsW += buttonW(l)
	}
	lead := f.name() + " wants to " + plainTool(p.Tool, "")
	room := f.paneW() - 20 - 16 - 12 - textW(lead, 13, false) - 12 - 40 - buttonsW
	chip, h, cut := fitCommand(detail, room, f.expanded == p.ReqID)
	f.cmdCut = cut
	var buttons []caution.Node
	groupW := buttonsW
	if cut {
		buttons = append(buttons, caution.Button("Show all").Tip(showAllTip()).
			OnClick(func() { f.expanded = p.ReqID; f.buildCard(f.a.Snapshot()) }))
		groupW += showAllW
	}
	buttons = append(buttons,
		caution.Button(denyLabel).OnClick(func() { a.Answer(p.ReqID, false, false, nil) }),
		f.alwaysProject(p),
		f.always(p),
		caution.Button(allowLabel).Primary().OnClick(func() { a.Answer(p.ReqID, true, false, nil) }),
	)
	right := caution.VStack().Gap(6).Align("end").Anchor(caution.A{Right: px(20), Top: px(18)}).Kids(caution.HStack().Gap(6).Align("center").Kids(buttons...))
	rightH := 28.0
	if p.CanAlways {
		lines, _ := wrapCommand(alwaysRule(f.a.meta().Provider, p), max(12, int(buttonsW/(ruleFont*monoEm))), 0)
		right.Add(caution.Label(strings.Join(lines, "\n")).FontSize(ruleFont).Mono().Color("$inkFaint").Wrap().Width(buttonsW))
		rightH += 6 + float64(len(lines))*ruleLineH
	}
	f.card.Height(max(64+h-24, rightH+36)).Kids(
		caution.Panel().Width(3).Bg("$stNeed").Anchor(caution.A{Left: px(0), Top: px(0), Bottom: px(0)}),
		caution.HStack().Gap(12).Align("start").Anchor(caution.A{Left: px(20), Right: px(groupW + 40), Top: px(20)}).Kids(
			caution.HStack().Gap(12).Align("center").Height(24).Kids(icon(icHand, 16, "$stNeed"), caution.Label(lead).FontSize(13).Weight(600).Color("$stNeed")),
			chip,
		),
		right,
	)
}

const projectLabel = "Always in project"

func (f *focusView) paneW() float64 {
	w := 1320.0
	if f.v.s != nil {
		w, _ = f.v.s.Viewport()
	}
	return w - sidebarWidth(float64(f.v.set.SidebarW))
}

func (f *focusView) ask(p *Pending) {
	f.prompt.asked = p.ReqID
	a := f.a
	v := f.v
	if p.Tool == "ExitPlanMode" {
		plan, _ := p.Input["plan"].(string)
		d := caution.Dialog("Review the plan").CardSize(720, 560).Kids(
			caution.Scroll().Anchor(caution.A{Left: px(20), Right: px(20), Top: px(12), Bottom: px(64)}).Kids(
				caution.VStack().Align("stretch").Anchor(caution.A{Left: px(0), Right: px(0), Top: px(0)}).Kids(linkText(newFileLinker(a.meta()).markdown(plan), v.openLink).FontSize(14).Selectable()),
			),
			caution.HStack().Gap(8).Anchor(caution.A{Right: px(20), Bottom: px(18)}).Kids(
				caution.Button("Keep planning").OnClick(func() { v.closeDialog(); a.Answer(p.ReqID, false, false, nil) }),
				caution.Button("Approve").Primary().OnClick(func() { v.closeDialog(); a.Answer(p.ReqID, true, false, nil) }),
			),
		)
		v.showDialog(d)
		f.prompt.dialog = d
		return
	}

	form := newAskForm(p.Questions, func(answers map[string]string) {
		v.closeDialog()
		a.Answer(p.ReqID, true, false, answers)
	})
	n := len(p.Questions)
	send := caution.Button("Answer").Width(92)
	var rows []*optionCard
	var fields []*caution.TextAreaNode
	var pages []*caution.StackNode
	strip := caution.HStack().Gap(4).Align("center").Anchor(caution.A{Left: px(10), CenterY: px(0)})
	scroll := caution.Scroll()
	var tabs []*askTabNode
	cur, hi := 0, -1
	var d *caution.DialogNode
	var foot *caution.PanelNode
	base, grow := 0.0, make([]float64, n)
	resize := func() {
		if d == nil {
			return
		}
		h := min(base+grow[cur], 680)
		d.CardSize(askW, h)
		foot.Anchor(caution.A{Left: px(1), Right: px(1), Top: px(h - barFootH - 1)})
	}
	answered := func(qi int) bool {
		return strings.TrimSpace(form.text[qi]) != "" || slices.Contains(slices.Collect(maps.Values(form.sel[qi])), true)
	}
	var show func(int)
	paint := func() {
		for i, c := range rows {
			c.set(form.picked(c.qi, c.label), i == hi)
		}
		ready := form.ready()
		send.SetLabel(map[bool]string{true: "Answer", false: "Next"}[ready || n == 1])
		send.Primary(ready || answered(cur)).Default(ready || answered(cur))
		for qi, t := range tabs {
			t.set(qi == cur, answered(qi))
		}
	}
	show = func(qi int) {
		cur, hi = qi, -1
		for i, pg := range pages {
			pg.Hidden(i != qi)
		}
		paint()
		resize()
	}
	advance := func() {
		if form.ready() {
			form.submit()
			return
		}
		for d := 1; d < n; d++ {
			if qi := (cur + d) % n; !answered(qi) {
				show(qi)
				return
			}
		}
	}
	form.onClearText = func(qi int) { fields[qi].SetValueNow("").NavKeys(true) }
	form.onChange = paint
	move := func(d int) {
		var in []int
		for i, c := range rows {
			if c.qi == cur {
				in = append(in, i)
			}
		}
		if len(in) == 0 {
			return
		}
		at := slices.Index(in, hi)
		switch {
		case at < 0 && d > 0:
			at = 0
		case at < 0:
			at = len(in) - 1
		default:
			at = (at + d + len(in)) % len(in)
		}
		hi = in[at]
		paint()
		rows[hi].node.Reveal()
	}
	enter := func() {
		if hi >= 0 && strings.TrimSpace(form.text[cur]) == "" && !form.picked(cur, rows[hi].label) {
			form.pick(cur, rows[hi].label)
			return
		}
		advance()
	}
	tallest := 0.0
	for qi, q := range p.Questions {
		page := caution.VStack().Gap(2).Align("stretch").NoFade().Anchor(caution.A{Left: px(0), Right: px(0), Top: px(0)})
		ph := 0.0
		if n == 1 && q.Header != "" {
			page.Add(caution.Panel().Height(barHeadH).NoFade().Kids(
				caution.Label(strings.ToUpper(q.Header)).FontSize(10).Weight(650).Color("$inkFaint").Anchor(caution.A{Left: px(12), Bottom: px(6)})))
			ph += barHeadH + 2
		} else {
			page.Add(caution.Panel().Height(6))
			ph += 8
		}
		qh := float64(len(wrapLines(q.Question, 14, askW-40)))*20 + 2
		page.Add(caution.Panel().Height(qh).NoFade().Kids(
			linkText(linkSpans(caution.Span{Text: q.Question, Bold: true}), v.openLink).FontSize(14).
				Anchor(caution.A{Left: px(12), Right: px(12), Top: px(2)})))
		ph += qh + 2
		for _, o := range q.Options {
			c := newOptionCard(o, qi, q.MultiSelect, v.openLink)
			i := len(rows)
			rows = append(rows, c)
			c.onPick = func() {
				hi = i
				form.pick(qi, c.label)
			}
			page.Add(c.node)
			ph += c.h + 2
		}
		other := caution.TextArea("").Placeholder("Or type an answer").Rows(2).MaxRows(6).EnterSends().NavKeys(true)
		box := caution.Panel().Height(askOtherH).NoFade().Kids(other.Anchor(caution.A{Left: px(6), Right: px(6), Top: px(6)}))
		other.OnInput(func(s string) {
			other.NavKeys(s == "")
			form.typed(qi, s)
		})
		other.OnSubmit(func(string) { enter() })
		other.OnNav(move)
		other.OnHeight(func(fh float64) {
			box.Height(max(fh+12, askOtherH))
			grow[qi] = max(0, fh+12-askOtherH)
			if qi == cur {
				resize()
			}
		})
		fields = append(fields, other)
		page.Add(box)
		ph += askOtherH + 2
		pages = append(pages, page)
		scroll.Add(page)
		tallest = max(tallest, ph)
		if n > 1 {
			t := newAskTab(askTabLabel(q, qi), func() { show(qi) })
			tabs = append(tabs, t)
			strip.Add(t.node)
		}
	}
	send.OnClick(advance)
	tabsH := 0.0
	if n > 1 {
		tabsH = askTabsH
	}
	base = askTopH + tabsH + barFootH + 6 + tallest
	h := min(base, 680)
	foot = caution.Panel().Height(barFootH).Bg("$panelAlt").Anchor(caution.A{Left: px(1), Right: px(1), Top: px(h - barFootH - 1)})
	kids := []caution.Node{
		caution.Panel().Height(askTopH).Anchor(caution.A{Left: px(0), Right: px(0), Top: px(0)}).Kids(
			caution.HStack().Gap(10).Align("center").Anchor(caution.A{Left: px(16), Right: px(16), Top: px(0), Bottom: px(0)}).Kids(
				icon(icSparkles, 16, "$accent"), caution.Label(f.name()+" is asking").FontSize(14).Weight(600)),
			caution.Panel().Height(1).Bg("$edgeSoft").Anchor(caution.A{Left: px(0), Right: px(0), Bottom: px(0)})),
		scroll.Anchor(caution.A{Left: px(6), Right: px(6), Top: px(askTopH + tabsH + 4), Bottom: px(barFootH + 4)}),
		foot.Kids(
			caution.HStack().Gap(8).Align("center").Anchor(caution.A{Right: px(10), CenterY: px(0)}).Kids(
				caution.Button(map[bool]string{true: "Skip all questions", false: "Don't answer"}[n > 1]).Tip(skipTip(n, f.name())).OnClick(func() { v.closeDialog(); a.Answer(p.ReqID, false, false, nil) }),
				send,
			),
		),
	}
	if n > 1 {
		kids = append(kids, caution.Panel().Height(tabsH).Anchor(caution.A{Left: px(0), Right: px(0), Top: px(askTopH)}).Kids(
			strip,
			caution.Panel().Height(1).Bg("$edgeSoft").Anchor(caution.A{Left: px(0), Right: px(0), Bottom: px(0)})))
	}
	show(0)
	d = caution.Dialog("").CardSize(askW, h).Kids(kids...)
	v.showDialog(d)
	f.prompt.dialog = d
	v.askSend = advance
}

func askTabLabel(q driver.Question, qi int) string {
	if q.Header != "" {
		return q.Header
	}
	return fmt.Sprint("Question ", qi+1)
}

func skipTip(n int, who string) string {
	if n > 1 {
		return fmt.Sprint("Decline all ", n, " questions. ", who, " goes on without your answers")
	}
	return "Decline the question. " + who + " goes on without your answer"
}

type askTabNode struct {
	node        *caution.PanelNode
	mark, label *caution.LabelNode
}

func newAskTab(label string, pick func()) *askTabNode {
	t := &askTabNode{
		mark:  icon(icCircle, 12, "$inkFaint").Anchor(caution.A{Left: px(10), CenterY: px(0)}),
		label: caution.Label(label).FontSize(12).Anchor(caution.A{Left: px(28), CenterY: px(0)}),
	}
	t.node = caution.Panel().Width(textW(label, 12, false)+42).Height(28).Radius(6).NoFade().Kids(
		t.mark, t.label,
		caution.Glass().HoverFill("$hover").Anchor(fill()).OnPick(func(_, _ float64, _ caution.Node) { pick() }),
	)
	t.set(false, false)
	return t
}

func (t *askTabNode) set(on, done bool) {
	t.node.Bg(map[bool]string{true: "$control", false: "$panel"}[on])
	t.label.Weight(map[bool]int{true: 600, false: 500}[on]).Color(map[bool]string{true: "$ink", false: "$inkDim"}[on])
	if done {
		t.mark.SetText(icCheck).Color("$accent")
		return
	}
	t.mark.SetText(icCircle).Color("$inkFaint")
}

const noneSelected = "None selected"

type askForm struct {
	qs          []driver.Question
	sel         []map[string]bool
	text        []string
	send        func(map[string]string)
	sent        bool
	onClearText func(int)
	onChange    func()
}

func newAskForm(qs []driver.Question, send func(map[string]string)) *askForm {
	f := &askForm{qs: qs, send: send, text: make([]string, len(qs))}
	for range qs {
		f.sel = append(f.sel, map[string]bool{})
	}
	return f
}

func (f *askForm) pick(qi int, label string) {
	if f.text[qi] != "" {
		f.text[qi] = ""
		if f.onClearText != nil {
			f.onClearText(qi)
		}
	}
	if f.qs[qi].MultiSelect {
		f.sel[qi][label] = !f.sel[qi][label]
	} else {
		f.sel[qi] = map[string]bool{label: true}
	}
	f.changed()
}

func (f *askForm) typed(qi int, s string) {
	f.text[qi] = s
	if strings.TrimSpace(s) != "" {
		f.sel[qi] = map[string]bool{}
	}
	f.changed()
}

func (f *askForm) picked(qi int, label string) bool { return f.sel[qi][label] }

func (f *askForm) answer(qi int) string {
	if x := strings.TrimSpace(f.text[qi]); x != "" {
		return x
	}
	var sel []string
	for _, o := range f.qs[qi].Options {
		if f.sel[qi][o.Label] {
			sel = append(sel, o.Label)
		}
	}
	if len(sel) == 0 && f.qs[qi].MultiSelect {
		return noneSelected
	}
	return strings.Join(sel, ", ")
}

func (f *askForm) ready() bool {
	for qi := range f.qs {
		if f.answer(qi) == "" {
			return false
		}
	}
	return true
}

func (f *askForm) submit() {
	if f.sent || !f.ready() {
		return
	}
	f.sent = true
	answers := map[string]string{}
	for qi, q := range f.qs {
		answers[q.Question] = f.answer(qi)
	}
	f.send(answers)
}

func (f *askForm) changed() {
	if f.onChange != nil {
		f.onChange()
	}
}

func (f *focusView) restyle() {
	if f.bar != nil {
		f.bar.Remove()
		f.bar = nil
	}
	if f.state != Working && f.state != Starting {
		return
	}
	r, g, b := tokenRGB(f.v.set, stateToken(f.state))
	tint := map[string]float64{"tintR": r, "tintG": g, "tintB": b, "u_fps": motionFPS}
	f.bar = caution.Shader(caution.FX{Frag: barFrag, Animate: true, Uniforms: tint}).Height(2).
		Anchor(caution.A{Left: px(0), Right: px(0), Top: px(0)})
	f.statusBar.Add(f.bar)
}

func (f *focusView) hint() string {
	if providerOf(f.a.meta()) == "claude" {
		return "Message " + f.name() + ", / for commands and skills, @ for a file"
	}
	return "Message " + f.name() + ", @ for a file"
}

func (f *focusView) name() string {
	if f.a == f.v.hub.Dispatcher {
		return "Dispatcher"
	}
	return providerName(f.a.meta().Provider)
}

func (f *focusView) fileLinker() *fileLinker {
	m := f.a.meta()
	key := fmt.Sprint(m.Cwd, "|", m.Host, "|", m.Cloud != nil)
	if f.linker == nil || f.linkerKey != key {
		f.linker, f.linkerKey = newFileLinker(m), key
		if f.linker != nil {
			f.linker.checks.late = func() { f.v.s.Update(f.relink) }
		}
	}
	return f.linker
}

func (f *focusView) relink() {
	if f.v.focus != f {
		return
	}
	fl := f.fileLinker()
	for i := range f.shown {
		sh := &f.shown[i]
		if sh.unlinked == "" || sh.text == nil {
			continue
		}
		md, unsure := sh.unlinked, fl.unsure()
		spans := fl.markdown(md)
		if fl.unsure() == unsure {
			sh.unlinked = ""
		}
		if slices.Equal(spans, sh.spans) {
			continue
		}
		sh.spans = spans
		sh.text.SetSpans(spans...)
		f.copyMenus(sh.gutter.Parent(), md, spans)
		if f.find != nil {
			delete(f.find.painted, i)
		}
	}
	if f.find != nil && f.find.on {
		f.find.paint()
	}
}

func (f *focusView) always(p *Pending) caution.Node {
	if !p.CanAlways {
		return caution.Panel().Width(0)
	}
	return caution.Button(alwaysLabel).Tip(alwaysRule(f.a.meta().Provider, p)).
		OnClick(func() { f.a.Answer(p.ReqID, true, true, nil) })
}

func (f *focusView) alwaysProject(p *Pending) caution.Node {
	m := f.a.meta()
	if !canAllowProject(m, p) {
		return caution.Panel().Width(0)
	}
	path := projectSettingsPath(m)
	return caution.Button(projectLabel).Tip("Allow this in every Claude session in the project. Saves the rule to " + driver.ShortPath(path) + ".").
		OnClick(func() {
			if err := f.a.AllowProject(p); err != nil {
				a := f.a
				a.mu.Lock()
				a.addEntry(Entry{Kind: EntryNote, Text: "Could not save the rule for the project: " + err.Error() + ". Allowed it for this session."})
				a.mu.Unlock()
				a.changed()
				a.Answer(p.ReqID, true, true, nil)
			}
		})
}

const (
	askW      = 680.0
	askTopH   = 52.0
	askTabsH  = 44.0
	askOtherH = 64.0
	askTextW  = askW - 12 - 48 - 8
)

type optionCard struct {
	node   *caution.PanelNode
	mark   *caution.LabelNode
	label  string
	qi     int
	multi  bool
	h      float64
	onPick func()
}

func newOptionCard(o driver.Option, qi int, multi bool, open func(string)) *optionCard {
	c := &optionCard{label: o.Label, qi: qi, multi: multi}
	c.h = 14 + float64(len(wrapLines(o.Label, 13, askTextW)))*18
	if o.Description != "" {
		c.h += 2 + float64(len(wrapLines(o.Description, 12, askTextW)))*16
	}
	c.h = max(c.h, barRowH)
	c.mark = icon("", 13, "$inkFaint").Width(14).Anchor(caution.A{Left: px(12), Top: px(8)})
	text := caution.VStack().Gap(2).Align("stretch").Anchor(caution.A{Left: px(36), Right: px(12), Top: px(7)}).Kids(
		caution.Label(o.Label).FontSize(13).Wrap())
	if o.Description != "" {
		text.Add(linkText(textSpans(o.Description), open).ClickThrough().FontSize(12).Color("$inkDim"))
	}
	c.node = caution.Panel().Height(c.h).Radius(6).NoFade().Kids(
		c.mark,
		caution.Glass().HoverFill("$hover").Anchor(fill()).
			OnPick(func(_, _ float64, _ caution.Node) {
				if c.onPick != nil {
					c.onPick()
				}
			}),
		text,
	)
	c.set(false, false)
	return c
}

func (c *optionCard) set(on, lit bool) {
	c.node.Bg(map[bool]string{true: "$control", false: "$panel"}[lit])
	switch {
	case on:
		c.mark.SetText(icCheck).Color("$accent")
	case c.multi:
		c.mark.SetText(icSquare).Color("$inkFaint")
	default:
		c.mark.SetText(icCircle).Color("$inkFaint")
	}
}

func wrapLines(s string, size, width float64) []string {
	var lines []string
	for _, para := range strings.Split(s, "\n") {
		line := ""
		for _, w := range strings.Fields(para) {
			next := w
			if line != "" {
				next = line + " " + w
			}
			if line != "" && textW(next, size, false)*1.05 > width {
				lines = append(lines, line)
				line = w
				continue
			}
			line = next
		}
		lines = append(lines, line)
	}
	return lines
}

func (f *focusView) waitCard(s Snapshot) {
	a := f.a
	f.card.Height(56).Kids(
		caution.Panel().Width(3).Bg("$stNeed").Anchor(caution.A{Left: px(0), Top: px(0), Bottom: px(0)}),
		caution.Label(f.name()+" hit its usage limit. Switchboard resumes it at "+resumeLabel(s.Meta.ResumeAt, clock())+".").
			FontSize(13).Weight(600).Color("$stNeed").Anchor(caution.A{Left: px(24), CenterY: px(0)}),
		caution.HStack().Gap(8).Align("center").Anchor(caution.A{Right: px(20), CenterY: px(0)}).Kids(
			caution.Button("Stop waiting").Tip("Leave it Ready; nothing is sent").OnClick(func() { go a.CancelWait() }),
			caution.Button("Resume now").Primary().Tip("Send the continue message now").OnClick(func() { go a.ResumeNow() }),
		),
	)
}
