package main

import (
	"fmt"
	"path/filepath"
	"strings"
	"time"

	caution "github.com/nullentropy/caution"

	"switchboard/driver"
	"switchboard/host"
)

type tile struct {
	v *View
	a *Agent

	icon, miniIcon            *stateMark
	node, working             *caution.PanelNode
	pin, miniPin              *pinBar
	title, trail, where, meta *caution.LabelNode
	agent, action             *caution.StackNode
	status                    *caution.RichTextNode
	card, row, mini           *caution.PanelNode
	fix                       *caution.StackNode
	miniTitle, miniAgent      *caution.LabelNode
	miniLine                  *caution.RichTextNode
	miniHost                  *caution.LabelNode
	unseen, miniUnseen        *caution.StackNode
	trailRow                  *caution.StackNode
	diff                      *caution.RichTextNode
	files                     *caution.LabelNode
	statusThinking            thinkingLabel
	statusSent, miniSent      sentSpans
	op, miniOp                *opSlot
	flags                     *flagRow
	targets                   []*caution.PanelNode
	needFX                    []*caution.PanelNode

	snap     Status
	state    State
	pendKey  string
	agentKey string
	selected bool
	turnFrom time.Time
	cardCut  bool
	rowCut   bool
	expanded string
	pace     workPace
	statBox  *caution.PanelNode
	statHit  bool
	finRev   int
}

func icon(glyph string, size float64, color string) *caution.LabelNode {
	return caution.Label(glyph).Font("Lucide").FontSize(size).Color(color)
}

func textW(s string, size float64, mono bool) float64 {
	t := currentText()
	per := size * 0.56 * t.uiScale
	if mono {
		per = size * 0.62 * t.monoScale
	}
	return float64(len([]rune(expandTabs(s)))) * per
}

func kbdW(keys string) float64 { return textW(keys, 10, true) + 10 }

func kbd(keys string) *caution.PanelNode {
	return caution.Panel().Width(kbdW(keys)).Height(18).Bg("$panelAlt").Border("$edge", 1).Radius(4).Kids(
		caution.Label(keys).FontSize(10).Mono().Color("$inkDim").Anchor(caution.A{CenterX: px(0), CenterY: px(0)}))
}

func chip(text, glyph string) *caution.PanelNode { return inkChip(text, glyph, "$inkFaint") }

func inkChip(text, glyph, ink string) *caution.PanelNode {
	return caution.Panel().Width(textW(text, 11, false)+30).Height(20).Bg("$panelAlt").Radius(5).Kids(
		icon(glyph, 11, ink).Anchor(caution.A{Left: px(7), CenterY: px(0)}),
		caution.Label(text).FontSize(11).Weight(550).Color("$inkDim").Anchor(caution.A{Left: px(22), CenterY: px(0)}))
}

func codeChip(text string, size float64) *caution.PanelNode {
	return caution.Panel().Width(textW(text, size, true) + 14).Height(size + 12).Bg("$codeBg").Radius(5).Kids(
		caution.Label(text).FontSize(size).Mono().Color("$ink").Anchor(caution.A{Left: px(7), CenterY: px(0)}))
}

func iconButton(glyph, tip string, fn func()) *caution.PanelNode {
	return caution.Panel().Width(28).Height(28).Radius(7).Bg("$panelAlt").Border("$edgeSoft", 1).Kids(
		icon(glyph, 14, "$inkDim").Anchor(caution.A{CenterX: px(0), CenterY: px(0)}),
		caution.Glass().Anchor(fill()).Tip(tip).OnPick(func(_, _ float64, _ caution.Node) { fn() }),
	)
}

const tileRadius = 12.0

func (v *View) sessionMenu(a *Agent) []caution.ContextItem {
	if v.hub.isArchived(a) {
		return []caution.ContextItem{
			{Title: "Open", OnPick: func() { v.openArchivedSession(a) }},
			{Title: "Restore", OnPick: func() { go v.hub.Restore(a) }},
			{Sep: true},
			{Title: "Remove…", OnPick: func() { v.confirmRemove(a) }},
		}
	}
	items := []caution.ContextItem{
		{Title: "Open", OnPick: func() { v.selectSession(a); v.openFocus(a) }},
		{Title: "Rename…", OnPick: func() { v.openRename(a) }},
		{Title: "Copy PR summary", OnPick: func() { go v.copySummary(a) }},
		{Title: "Copy as Markdown", OnPick: func() { go v.copyTranscript(a) }},
		{Title: "Save as Markdown…", OnPick: func() { go v.saveTranscript(a) }},
	}
	if len(v.set.Operators) > 0 && a != v.hub.Dispatcher {
		items = append(items, caution.ContextItem{Title: "Send to operator…", OnPick: func() { v.openSendTo(a, "") }})
	}
	if ref, ok := v.hub.reviewFor(a); ok {
		items = append(items, caution.ContextItem{Title: "Review", OnPick: func() { v.openReview(ref, a) }})
	}
	if canStage(a.meta()) {
		items = append(items, caution.ContextItem{Title: "Stage this session's changes", OnPick: func() { v.stageSession(a) }})
	}
	items = append(items, v.finishMenu(a)...)
	if a == v.hub.Dispatcher {
		return append(items, caution.ContextItem{Sep: true}, caution.ContextItem{Title: "Interrupt", OnPick: a.Interrupt})
	}
	return append(items, []caution.ContextItem{
		{Sep: true},
		{Title: "Interrupt", OnPick: a.Interrupt},
		{Title: "End session…", OnPick: func() { v.confirmEnd(a) }},
		{Sep: true},
		{Title: "Archive", OnPick: func() { v.archiveSession(a) }},
		{Title: "Remove…", OnPick: func() { v.confirmRemove(a) }},
	}...)
}

func newTile(v *View, a *Agent) *tile {
	t := &tile{v: v, a: a, state: -1}
	open := func() { v.selectSession(a); v.openFocus(a) }
	t.icon = newMark(v.set, v.later(), "", 18, "$stWork")
	t.title = caution.Label("").FontSize(14).Weight(620)
	t.op = newOpSlot(12, 14)
	t.unseen, t.miniUnseen = caution.HStack().Align("center"), caution.HStack().Align("center")
	t.miniOp = newOpSlot(11, 12)
	t.agent = caution.HStack().Gap(6)
	t.flags = newFlagRow()
	t.status = previewText(nil, v.openLink).FontSize(13).Grow(1)
	t.statusThinking.n = t.status
	t.statBox = caution.Panel().Height(18).Kids(caution.HStack().Align("center").Anchor(fill()).Kids(t.status))
	t.trail = caution.Label("").FontSize(12).Mono().Color("$inkFaint").Clips().Grow(1)
	t.where = caution.Label("").FontSize(11).Color("$inkFaint").Clips().Grow(1)
	t.meta = caution.Label("").FontSize(11).Mono().Color("$inkFaint")
	t.diff = changeTag()
	t.files = caution.Label("").FontSize(11).Color("$inkFaint")
	t.action = caution.HStack().Gap(6).Align("center")
	t.fix = caution.HStack().Gap(8).Align("center").Height(0)
	t.trailRow = caution.HStack().Align("center").Height(18).Clips().Kids(t.trail)

	content := caution.VStack().Gap(8).Pad(14).Align("stretch").Anchor(fill()).Kids(
		caution.HStack().Gap(8).Align("center").Kids(t.icon.box, caution.HStack().Align("center").Kids(t.op.after(t.title), t.unseen), t.agent, t.flags.box),
		t.statBox,
		t.fix,
		t.trailRow,
		caution.HStack().Gap(10).Align("center").Height(28).Kids(t.where, t.diff, t.files, t.meta, t.action),
	)
	ctx := v.sessionMenu(a)
	t.working = caution.Panel()
	glass := caution.Glass().HoverFill("$hover").Anchor(fill()).Tip("Open").OnPick(func(_, _ float64, _ caution.Node) { open() })
	t.pin = newPinBar()
	t.node = caution.Panel().Radius(tileRadius).Clips().Height(tileH).Context(ctx...).Kids(t.working, glass, content, t.pin.node)

	t.miniIcon = newMark(v.set, v.later(), "", 15, "$stReady")
	t.miniTitle = caution.Label("").FontSize(13).Weight(600)
	t.miniAgent = icon(icSparkles, 11, "$inkFaint")
	t.miniLine = previewText(nil, v.openLink).FontSize(12).Color("$inkDim").Grow(1)
	t.miniHost = caution.Label("").FontSize(11).Weight(550).Color("$inkFaint")
	t.miniPin = newPinBar()
	t.mini = caution.Panel().Height(64).Bg("$panel").Radius(10).Border("$edgeSoft", 1).Clips().Kids(
		t.miniPin.node,
		caution.Glass().HoverFill("$hover").Anchor(fill()).OnPick(func(_, _ float64, _ caution.Node) { open() }),
		caution.VStack().Gap(5).Anchor(caution.A{Left: px(12), Right: px(12), CenterY: px(0)}).Align("stretch").Kids(
			caution.HStack().Gap(7).Align("center").Kids(t.miniIcon.box, caution.HStack().Align("center").Kids(t.miniOp.after(t.miniTitle), t.miniUnseen), t.miniAgent, t.miniHost),
			caution.HStack().Kids(caution.Panel().Width(19), t.miniLine),
		),
	).Context(ctx...)
	t.showChanges(v.hub.changesOf(a))
	v.hub.ensureChanges(a)
	return t
}

func (t *tile) update(s Status) {
	t.snap = s
	t.pin.set(s.Pins)
	t.miniPin.set(s.Pins)
	t.pace.note(s.EntryCount, time.Now())
	stateChanged := s.State != t.state
	t.state = s.State
	t.turnFrom = s.TurnFrom
	tok := "$" + stateToken(s.State)
	t.icon.set(t.v.set, stateIcon(s.State), tok)
	t.title.SetText(clip(s.Meta.Title, 26))
	t.op.show(t.v, s.Meta.Operator)
	t.miniOp.show(t.v, s.Meta.Operator)
	t.showAgent(s)
	t.showUnseen(s)
	status, color := statusSpans(s)
	shown := clipSpans(status, 58)
	t.statusSent.set(t.status, shown).Color(color)
	t.statusThinking.set(t.v.set, spanText(shown), 13, false, thinking(s))
	t.showStatusHit(s)
	where := filepath.Base(s.Meta.Cwd)
	if s.Branch != "" {
		where += " / " + s.Branch
	}
	switch {
	case s.Meta.Cloud != nil:
		where = "cloud: " + where
	case s.Meta.Host != "":
		where = s.Meta.Host + ": " + where
	}
	if s.Meta.Goal != "" {
		where = s.Meta.Goal + "  ·  " + where
	}
	t.where.SetText(clip(where, 40))
	fs := t.v.hub.sessionFlags(t.a, s, true)
	if t.headW(clip(s.Meta.Title, 26), flagsW(fs)) > tileW-28 {
		fs = bareFlags(fs)
	}
	t.flags.set(fs)
	if n := t.a.changedFileCount(); n > 0 {
		t.files.SetText(plural(n, "file")).Tip(fmt.Sprintf("%s edited %s", s.Meta.Title, plural(n, "file")))
	} else {
		t.files.SetText("")
	}
	t.updateTrail(s)

	t.miniIcon.set(t.v.set, stateIcon(s.State), tok)
	t.miniTitle.SetText(clip(s.Meta.Title, 24))
	t.miniSent.set(t.miniLine, clipSpans(status, 54))
	if color == "$stFail" {
		t.miniLine.Color(color)
	} else {
		t.miniLine.Color("$inkDim")
	}
	t.miniHost.SetText(tileHost(s.Meta))

	key := ""
	if len(s.Pending) > 0 {
		key = s.Pending[0].ReqID
	}
	finRev := -1
	if s.Finish != nil {
		finRev = s.Finish.Rev
	}
	if stateChanged || key != t.pendKey || finRev != t.finRev {
		t.pendKey, t.finRev = key, finRev
		t.cardCut, t.rowCut = false, false
		t.buildAction(s)
		t.buildFix(s)
		t.card, t.row, t.targets = nil, nil, nil
		if s.State == NeedsYou && len(s.Pending) > 0 {
			t.card, t.row = t.inboxCard(s), t.inboxRow(s)
			t.rowCut = len([]rune(driver.OneLine(pendingDetail(s.Pending[0])))) > rowCmdMax
			t.targets = []*caution.PanelNode{t.card, t.row}
			t.setTarget(false)
		}
		t.restyle()
	}
	t.tickClock()
}

func (t *tile) showStatusHit(s Status) {
	hit := subsViewable(s.Meta) && len(s.Subs) > 0 && (s.State == Background || s.State == Working && helperLine(s.Subs) != "")
	if hit == t.statHit {
		return
	}
	t.statHit = hit
	kids := kidsOf(t.statBox)
	if hit {
		a := t.a
		t.statBox.Add(caution.Glass().HoverFill("$hover").Anchor(fill()).Tip("Show what it is doing").
			OnPick(func(_, _ float64, _ caution.Node) { t.v.selectSession(a); t.v.openSubs(a, "") }))
		return
	}
	for _, k := range kids[1:] {
		k.Remove()
	}
}

func fixCommand(err string) (string, bool) {
	if _, cmd, ok := strings.Cut(err, "`"); ok {
		if cmd, _, ok = strings.Cut(cmd, "`"); ok {
			return cmd, true
		}
	}
	return "", false
}

func (t *tile) buildFix(s Status) {
	t.fix.Clear()
	cmd, ok := fixCommand(s.Err)
	if s.State != Failed || !ok {
		t.fix.Height(0)
		t.trailRow.Height(18)
		t.node.Height(tileH)
		return
	}
	t.trailRow.Height(0)
	t.node.Height(156)
	t.fix.Height(26).Kids(
		caution.Label("Run in a terminal").FontSize(12).Color("$inkDim"),
		caution.Panel().Width(textW(cmd, 12, true)+16).Height(24).Bg("$codeBg").Radius(5).Kids(
			caution.RichText(caution.Span{Text: cmd, Mono: true}).FontSize(12).Selectable().
				Anchor(caution.A{Left: px(8), CenterY: px(0)})),
		caution.Label("then retry").FontSize(12).Color("$inkDim"),
	)
}

func (t *tile) agentChip(m Meta) *caution.PanelNode {
	glyph, ink := sessionGlyph(t.v.set, m, "$inkFaint")
	return inkChip(providerName(m.Provider), glyph, ink)
}

func (t *tile) agentMark(m Meta, size float64) *caution.LabelNode {
	glyph, ink := sessionGlyph(t.v.set, m, "$inkFaint")
	return icon(glyph, size, ink)
}

func (t *tile) showAgent(s Status) {
	glyph, ink := sessionGlyph(t.v.set, s.Meta, "$inkFaint")
	where := tileHost(s.Meta)
	key := strings.Join([]string{s.Meta.Provider, glyph, ink, where}, "|")
	t.miniAgent.SetText(glyph).Color(ink)
	if key == t.agentKey {
		return
	}
	t.agentKey = key
	t.agent.Clear()
	t.agent.Add(t.agentChip(s.Meta))
	if where != "" {
		t.agent.Add(chip(where, icTerminal))
	}
}

func (t *tile) headW(title string, flags float64) float64 {
	w := propW(t.icon.box) + 8 + labelW(title, 14, 620) + 8 + stackW(t.op.box) + 8 + stackW(t.unseen) + 8 + stackW(t.agent)
	if flags > 0 {
		w += 8 + flags
	}
	return w
}

func (t *tile) showUnseen(s Status) {
	on := s.Unseen
	markUnseen(t.unseen, on)
	markUnseen(t.miniUnseen, on)
}

func (t *tile) setSelected(on bool) {
	if t.selected != on {
		t.selected = on
		t.restyle()
	}
}

func (t *tile) setTarget(on bool) {
	ring, rw := "$edgeSoft", 1.0
	if on {
		ring, rw = "$stNeed", 2.0
	}
	for _, n := range t.targets {
		n.Bg("$needBg").Border(ring, rw)
	}
	t.needLook()
}

func trailLabel(e toolStep) string {
	switch e.Tool {
	case "Read", "Edit", "Write", "MultiEdit", "Delete", "Move":
		return strings.ToLower(e.Tool) + " " + filepath.Base(e.Text)
	case "Bash":
		return e.Text
	case "Grep", "Glob":
		return "search " + e.Text
	}
	return strings.ToLower(e.Tool)
}

func (t *tile) updateTrail(s Status) {
	var steps []string
	for _, e := range s.Steps {
		step := trailLabel(e)
		switch {
		case e.Failed:
			step += " failed"
		case e.BG:
			step += " in background"
		}
		steps = append(steps, step)
	}
	for len(steps) > 1 && len([]rune(strings.Join(steps, "  ›  "))) > 52 {
		steps = steps[1:]
	}
	line := strings.Join(steps, "  ›  ")
	if line == "" {
		line = "No steps yet"
	}
	t.trail.SetText(clip(line, 52))
}

func statusLine(s Status) (string, string) {
	spans, color := statusSpans(s)
	return spanText(spans), color
}

func statusSpans(s Status) ([]caution.Span, string) {
	spans, color := statusText(s)
	if c := s.Meta.Cloud; c != nil && c.Kind == "codex" {
		spans, color = plainSpans("In "+cloudName(c.Kind)), "$stWork"
		switch {
		case c.Done:
			spans, color = plainSpans("Finished in "+cloudName(c.Kind)+"; bring it back from Commands"), "$stReady"
		case c.Status != "":
			spans = append(spans, caution.Span{Text: ", " + c.Status})
		}
	} else if c != nil {
		switch {
		case c.Unread != "":
			spans, color = plainSpans("Cannot read the cloud session: "+driver.OneLine(c.Unread)), "$stFail"
		case s.State == NeedsYou && len(s.Pending) > 0 && s.Pending[0].Tool == "":
			spans = plainSpans(strings.TrimSuffix("Needs you on claude.ai: "+s.Pending[0].Summary, ": "))
		case s.State == NeedsYou:
			spans = append(spans, caution.Span{Text: " on claude.ai"})
		case c.Status == "archived":
			spans, color = plainSpans("Archived on claude.ai"), "$inkFaint"
		case s.State == Done && c.Branch != "":
			spans, color = plainSpans("Pushed "+c.Branch+"; bring it back from Commands"), "$stReady"
		}
	} else if s.Meta.Host != "" && hostState(s.Meta.Host) != host.Connected {
		spans, color = append(plainSpans("Offline: "+s.Meta.Host+" is unreachable  ·  "), spans...), "$stFail"
	}
	if f := s.Finish; f != nil {
		switch {
		case f.Err != "":
			spans, color = plainSpans(finishTitle(f.CLI)+" failed: "+driver.OneLine(f.Err)), "$stFail"
		case f.Draft != nil:
			spans, color = plainSpans(finishTitle(f.CLI)+" is ready to review"), "$stReady"
		case f.Busy:
			spans = append(plainSpans("Preparing the "+finishNouns[f.CLI]+"  ·  "), spans...)
		}
	}
	if n := len(s.Queued); n > 0 {
		spans = append(plainSpans(map[bool]string{true: "1 message pending", false: fmt.Sprintf("%d messages pending", n)}[n == 1]+"  ·  "), spans...)
	}
	return spans, color
}

func statusText(s Status) ([]caution.Span, string) {
	if s.State == NeedsYou && len(s.Pending) > 0 {
		p := s.Pending[0]
		switch {
		case len(p.Questions) > 0:
			return append(plainSpans("Asks: "), oneLineSpans(textSpans(p.Questions[0].Question))...), "$stNeed"
		case p.Tool == "ExitPlanMode":
			return plainSpans("Has a plan for you to review"), "$stNeed"
		}
		return plainSpans("Wants to " + plainTool(p.Tool, p.Summary)), "$stNeed"
	}
	switch s.State {
	case Failed:
		if _, ok := fixCommand(s.Err); ok {
			first, _, _ := strings.Cut(s.Err, ". ")
			return plainSpans(strings.TrimSuffix(first, ".") + "."), "$stFail"
		}
		return plainSpans(driver.OneLine(s.Err)), "$stFail"
	case Waiting:
		return plainSpans(stateWords["wait"] + ", resumes " + resumeLabel(s.Meta.ResumeAt, clock())), "$stNeed"
	case Working, Starting:
		if h := helperLine(s.Subs); h != "" {
			return plainSpans(h), "$ink"
		}
		if s.Activity == "" {
			return plainSpans("Starting"), "$inkDim"
		}
		return plainSpans(plainActivity(s.Activity)), "$ink"
	case Background:
		return plainSpans(waitingOn(s.Subs)), "$stBg"
	}
	if s.Meta.Held {
		return plainSpans("Waiting for a free session slot"), "$inkDim"
	}
	if s.State == Interrupted {
		if s.Meta.Last == "background" {
			return plainSpans("Its background work stopped when Switchboard quit. A message picks it up again."), "$stNeed"
		}
		return plainSpans("Switchboard quit in the middle of its turn. A message picks it up again."), "$stNeed"
	}
	if s.Reply != "" {
		return s.replySpans(), "$inkDim"
	}
	if s.State == Ended {
		return plainSpans(stateWords["ended"] + ". A message picks it up again."), "$inkFaint"
	}
	return plainSpans("Waiting for your first message"), "$inkFaint"
}

func helperLine(subs []driver.Sub) string {
	for i := len(subs) - 1; i >= 0; i-- {
		if s := subs[i]; !s.BG && s.Activity != "" {
			return "Helper " + s.Desc + ": " + plainActivity(s.Activity)
		}
	}
	return ""
}

func plainActivity(act string) string {
	tool, rest, _ := strings.Cut(act, " ")
	if tool == "Thinking" || tool == "Writing" || tool == "Starting" || tool == "Reflecting" || tool == driver.Compacting {
		return act
	}
	s := plainTool(tool, rest)
	return strings.ToUpper(s[:1]) + s[1:]
}

func plainTool(tool, sum string) string {
	verb := map[string]string{
		"Read": "read", "Grep": "search for", "Glob": "find files", "Edit": "edit", "MultiEdit": "edit", "Write": "write",
		"Bash": "run", "WebFetch": "fetch", "WebSearch": "search the web for", "Task": "start a helper:", "Agent": "start a helper:",
	}[tool]
	if verb == "" {
		verb = "use " + tool
	}
	return strings.TrimSpace(verb + " " + sum)
}

func (t *tile) buildAction(s Status) {
	t.action.Clear()
	a := t.a
	switch s.State {
	case Working, Starting:
		t.action.Add(iconButton(icPause, "Interrupt this turn (.)", a.Interrupt))
	case Done, Ended, Interrupted, Background:
		t.action.Add(caution.Button("Reply").Tip("Open and write the next message (Enter)").OnClick(func() { t.v.openFocus(a) }))
	case Failed:
		t.action.Add(iconButton(icRetry, "Send the last message again", func() { go retry(a) }))
	case Waiting:
		t.action.Add(caution.HStack().Gap(6).Align("center").Kids(
			iconButton(icSquare, "Stop waiting for the limit", func() { go a.CancelWait() }),
			caution.Button("Resume now").Tip("Send the continue message now").OnClick(func() { go a.ResumeNow() }),
		))
		if r, ok := t.v.hub.roomElsewhere(a); ok {
			t.action.Add(caution.Button("Continue on " + accountLabel(r.name)).Primary().
				Tip(fmt.Sprintf("Move the conversation to the %s account, which has %.0f%% of its limit left", accountLabel(r.name), r.room)).
				OnClick(func() { t.v.continueElsewhere(a, r) }))
		}
	}
	if f := s.Finish; f != nil {
		t.action.Add(caution.Button(finishLabels[f.CLI]).Tip("Show the " + finishNouns[f.CLI]).OnClick(func() { t.v.openPRDialog(a, f.CLI) }))
	}
}

func retry(a *Agent) {
	s := a.Snapshot()
	for i := len(s.Entries) - 1; i >= 0; i-- {
		if s.Entries[i].Kind == EntryUser {
			a.SendImages(s.Entries[i].Text, s.Entries[i].Images)
			return
		}
	}
}

func (t *tile) inboxCard(s Status) *caution.PanelNode {
	a := t.a
	p := s.Pending[0]
	var ask caution.Node
	var buttons []caution.Node
	var rule string
	var buttonsW, extra float64
	switch {
	case s.Meta.Cloud != nil:
		text, _ := statusLine(s)
		url := s.Meta.Cloud.URL
		ask = caution.Label(clip(text, 90)).FontSize(13).Color("$ink")
		buttons = []caution.Node{
			caution.Button("Open on claude.ai").Primary().Tip("Only claude.ai can answer a cloud session's prompt").OnClick(func() { t.v.openWeb(url) }),
		}
	case len(p.Questions) > 0 || p.Tool == "ExitPlanMode":
		status, _ := statusSpans(s)
		ask = previewText(clipSpans(status, 90), t.v.openLink).FontSize(13).Color("$ink")
		buttons = []caution.Node{
			caution.Button("Answer").Primary().OnClick(func() { t.v.openFocus(a) }),
		}
	default:
		buttons = []caution.Node{
			caution.Button(denyLabel).OnClick(func() { a.Answer(p.ReqID, false, false, nil) }),
		}
		labels := []string{denyLabel, allowLabel}
		if p.CanAlways {
			label := alwaysLabel
			labels = append(labels, label)
			rule = alwaysRule(s.Meta.Provider, p)
			buttons = append(buttons, caution.Button(label).Tip(rule).OnClick(func() { a.Answer(p.ReqID, true, true, nil) }))
		}
		buttons = append(buttons, caution.Button(allowLabel).Primary().OnClick(func() { a.Answer(p.ReqID, true, false, nil) }))
		buttonsW = float64(len(labels)-1) * 6
		for _, l := range labels {
			buttonsW += buttonW(l)
		}
		lead := caution.Label("wants to " + plainTool(p.Tool, "")).FontSize(13).Color("$inkDim")
		room := t.v.wallW() - 18 - 16 - 18 - 14 - 14 - buttonsW
		inline := room - textW(lead.Prop("text").(string), 13, false) - 8
		stacked := inline < minInlineCmd
		if stacked {
			inline = room
		}
		cmd, h, cut := fitCommand(pendingDetail(p), inline, t.expanded == p.ReqID)
		t.cardCut = cut
		extra = h - 24
		if cut {
			buttons = append([]caution.Node{caution.Button("Show all").Tip(showAllTip()).OnClick(t.expandCommand)}, buttons...)
		}
		if stacked {
			ask = caution.VStack().Gap(4).Align("start").Kids(lead, cmd)
			extra += 21
		} else {
			ask = caution.HStack().Gap(8).Align("start").Kids(lead, cmd)
		}
	}
	waited := ""
	if !s.TurnFrom.IsZero() {
		waited = elapsed(time.Since(s.TurnFrom))
	}
	right := caution.VStack().Gap(6).Align("end").Kids(caution.HStack().Gap(6).Align("center").Height(inboxBand).Kids(buttons...))
	rightH := inboxBand
	if rule != "" {
		lines, _ := wrapCommand(rule, max(12, int(buttonsW/(ruleFont*monoEm))), 0)
		right.Add(caution.Label(strings.Join(lines, "\n")).FontSize(ruleFont).Mono().Color("$inkFaint").Wrap().Width(buttonsW))
		rightH += 6 + float64(len(lines))*ruleLineH
	}
	h := max(76+extra, rightH+76-inboxBand)
	return caution.Panel().Radius(12).Clips().Height(h).Kids(
		caution.Glass().HoverFill("$hover").Anchor(fill()).OnPick(func(_, _ float64, _ caution.Node) { t.v.selectSession(a); t.v.openFocus(a) }),
		caution.HStack().Gap(14).Align("start").Anchor(caution.A{Left: px(18), Right: px(16), Top: px(inboxTop)}).Kids(
			caution.HStack().Align("center").Height(inboxBand).Kids(icon(icHand, 18, "$stNeed")),
			caution.VStack().Gap(6).Grow(1).Kids(
				caution.HStack().Gap(8).Align("center").Kids(
					caution.Label(clip(s.Meta.Title, 28)).FontSize(14).Weight(620),
					t.agentChip(s.Meta),
					caution.Label(clip(filepath.Base(s.Meta.Cwd), 24)).FontSize(11).Color("$inkFaint"),
					caution.Label(waited).FontSize(11).Mono().Color("$inkFaint"),
				),
				ask,
			),
			right,
		),
	)
}

const (
	cmdFont     = 12.0
	cmdLineH    = 20.0
	cmdMaxLines = 6
	ruleFont    = 11.0
	ruleLineH   = 19.0
	monoEm      = 0.62
)

const minInlineCmd = 260.0

const (
	inboxTop  = 13.0
	inboxBand = 54.0
)

var showAllW = buttonW("Show all") + 8

func fitCommand(cmd string, width float64, all bool) (caution.Node, float64, bool) {
	chip, h, cut := commandChip(cmd, width, all)
	if cut {
		chip, h, cut = commandChip(cmd, width-showAllW, all)
	}
	return chip, h, cut
}

func pendingDetail(p *Pending) string {
	if c, ok := p.Input["command"].(string); ok {
		return c
	}
	return p.Summary
}

func (t *tile) cmdHidden() bool {
	if t.row != nil && t.row.Parent() != nil {
		return t.rowCut
	}
	return t.cardCut
}

func (t *tile) expandCommand() {
	if len(t.snap.Pending) == 0 {
		return
	}
	t.expanded = t.snap.Pending[0].ReqID
	t.pendKey = ""
	t.update(t.snap)
	if t.v.tiles != nil && t.v.tiles[t.a] == t && t.v.s != nil {
		t.v.layoutWall()
	}
}

func (v *View) wallW() float64 {
	w, _ := v.bodySize()
	return w - 2*wallPad
}

func commandChip(cmd string, width float64, all bool) (*caution.PanelNode, float64, bool) {
	limit := cmdMaxLines
	if all {
		limit = 0
	}
	lines, cut := wrapCommand(cmd, max(20, int((width-14)/(cmdFont*monoEm))), limit)
	longest := 0.0
	for _, l := range lines {
		longest = max(longest, textW(l, cmdFont, true))
	}
	h := float64(len(lines))*cmdLineH + 7
	return caution.Panel().Width(longest + 18).Height(h).Bg("$codeBg").Radius(5).Kids(
		caution.Label(strings.Join(lines, "\n")).FontSize(cmdFont).Mono().Color("$ink").Selectable().Wrap().
			Anchor(caution.A{Left: px(7), Right: px(4), Top: px(3)})), h, cut
}

func wrapCommand(text string, cols, limit int) ([]string, bool) {
	var lines []string
	for _, para := range strings.Split(strings.TrimRight(expandTabs(text), "\n"), "\n") {
		r := []rune(para)
		for len(r) > cols {
			cut := cols
			for i := cols; i > cols/2; i-- {
				if r[i] == ' ' {
					cut = i + 1
					break
				}
			}
			lines = append(lines, strings.TrimRight(string(r[:cut]), " "))
			r = r[cut:]
		}
		lines = append(lines, string(r))
	}
	if limit > 0 && len(lines) > limit {
		lines = lines[:limit]
		last := []rune(lines[limit-1])
		if len(last) >= cols {
			last = last[:cols-1]
		}
		lines[limit-1] = string(last) + "…"
		return lines, true
	}
	return lines, false
}

func alwaysRule(provider string, p *Pending) string {
	var parts []string
	for _, sg := range p.Suggestions {
		m, _ := sg.(map[string]any)
		switch m["type"] {
		case "addRules", "replaceRules":
			rules, _ := m["rules"].([]any)
			for _, r := range rules {
				rm, _ := r.(map[string]any)
				name, _ := rm["toolName"].(string)
				if c, _ := rm["ruleContent"].(string); c != "" {
					name += "(" + c + ")"
				}
				parts = append(parts, name)
			}
		case "addDirectories":
			dirs, _ := m["directories"].([]any)
			for _, d := range dirs {
				if d, ok := d.(string); ok {
					parts = append(parts, "files in "+d)
				}
			}
		case "setMode":
			mode, _ := m["mode"].(string)
			if i := indexOf(modes, mode); i >= 0 {
				mode = modeLabels[i]
			}
			parts = append(parts, mode+" mode")
		}
	}
	if len(parts) > 0 {
		return "Always allows " + strings.Join(parts, ", ") + " this session"
	}
	return providerName(provider) + " allows this again this session"
}

const rowCmdMax = 60

func rowAsk(p *Pending, open func(string)) caution.Node {
	if len(p.Questions) > 0 {
		return previewText(append(plainSpans("asks: "), clipSpans(textSpans(p.Questions[0].Question), 60)...), open).FontSize(13).Color("$inkDim")
	}
	if p.Tool == "ExitPlanMode" {
		return caution.Label("has a plan to review").FontSize(13).Color("$inkDim")
	}
	detail := p.Summary
	if c, ok := p.Input["command"].(string); ok {
		detail = driver.OneLine(c)
	}
	return caution.HStack().Gap(8).Align("center").Kids(
		caution.Label("wants to "+plainTool(p.Tool, "")).FontSize(13).Color("$inkDim"),
		codeChip(clip(detail, rowCmdMax), 12))
}

func (t *tile) inboxRow(s Status) *caution.PanelNode {
	a := t.a
	p := s.Pending[0]
	age := ""
	if !s.TurnFrom.IsZero() {
		age = elapsed(time.Since(s.TurnFrom))
	}
	var right []caution.Node
	if len(p.Questions) > 0 || p.Tool == "ExitPlanMode" {
		right = []caution.Node{caution.Button("Answer").Primary().OnClick(func() { t.v.openFocus(a) })}
	} else {
		right = []caution.Node{
			caution.Button(denyLabel).OnClick(func() { a.Answer(p.ReqID, false, false, nil) }),
			caution.Button(allowLabel).Primary().OnClick(func() { a.Answer(p.ReqID, true, false, nil) }),
		}
	}
	return caution.Panel().Radius(10).Clips().Height(52).Kids(
		caution.Glass().HoverFill("$hover").Anchor(fill()).OnPick(func(_, _ float64, _ caution.Node) { t.v.selectSession(a); t.v.openFocus(a) }),
		caution.HStack().Gap(12).Align("center").Anchor(caution.A{Left: px(16), Right: px(12), Top: px(0), Bottom: px(0)}).Kids(
			icon(icHand, 16, "$stNeed"),
			caution.Label(clip(s.Meta.Title, 22)).FontSize(13).Weight(620),
			t.agentMark(s.Meta, 12),
			rowAsk(p, t.v.openLink),
			caution.Panel().Grow(1),
			caution.Label(age).FontSize(11).Mono().Color("$inkFaint"),
			caution.HStack().Gap(6).Align("center").Kids(right...),
		),
	)
}

func (t *tile) tickClock() {
	var parts []string
	if t.state == Working || t.state == Starting || t.state == NeedsYou {
		if !t.turnFrom.IsZero() {
			parts = append(parts, elapsed(time.Since(t.turnFrom)))
		}
	}
	if c := ctxText(t.snap.CtxUsed, t.snap.CtxWindow); c != "" {
		parts = append(parts, c)
	}
	t.meta.SetText(strings.Join(parts, " · "))
	if t.state == Working || t.state == Starting {
		if r, changed := t.pace.next(time.Now()); changed {
			t.icon.pace(r)
		}
	}
}

const (
	paceWindow = 10 * time.Second
	paceBusy   = 6
	paceSlow   = 0.4
	paceFast   = 1.6
	paceEase   = 1.5
)

type workPace struct {
	seen    int
	started bool
	marks   []time.Time
	sent    float64
}

func (p *workPace) note(entries int, now time.Time) {
	if p.started && entries > p.seen {
		for range min(entries-p.seen, paceBusy) {
			p.marks = append(p.marks, now)
		}
		if n := len(p.marks); n > paceBusy {
			p.marks = p.marks[n-paceBusy:]
		}
	}
	p.seen, p.started = entries, true
}

func (p *workPace) next(now time.Time) (float64, bool) {
	keep := p.marks[:0]
	for _, m := range p.marks {
		if now.Sub(m) < paceWindow {
			keep = append(keep, m)
		}
	}
	p.marks = keep
	r := paceSlow + (paceFast-paceSlow)*min(float64(len(p.marks))/paceBusy, 1)
	changed := r != p.sent
	p.sent = r
	return r, changed
}

func elapsed(d time.Duration) string {
	d = d.Round(time.Second)
	if d < time.Minute {
		return fmt.Sprintf("%ds", int(d.Seconds()))
	}
	if d < time.Hour {
		return fmt.Sprintf("%dm %02ds", int(d.Minutes()), int(d.Seconds())%60)
	}
	return fmt.Sprintf("%dh %02dm", int(d.Hours()), int(d.Minutes())%60)
}

func (t *tile) restyle() {
	bg := "$panel"
	if t.state == Working || t.state == Starting {
		bg = "$workBg"
	}
	title := "$ink"
	if t.state == Done || t.state == Ended {
		title = "$inkDim"
	}
	t.title.Color(title)
	border, bw := "$edgeSoft", 1.0
	if t.selected {
		border, bw = "$accent", 2.0
	}
	t.mini.Border(border, bw)
	switch {
	case !t.selected:
	case t.state == Failed:
		border = "$stFail"
	case t.state == Working || t.state == Starting:
		border = "$stWork"
	}
	t.node.Bg(bg).Border(border, bw)
	t.working.Clear()
	t.working.Anchor(caution.A{Left: px(bw), Top: px(bw), Right: px(bw), Bottom: px(bw)})
	if t.state == Working || t.state == Starting {
		r, g, b := tokenRGB(t.v.set, "stWork")
		wr, wg, wb := tokenRGB(t.v.set, "workBg")
		t.working.Add(caution.Shader(caution.FX{Frag: pulseFrag, Animate: true, Uniforms: map[string]float64{
			"tintR": r, "tintG": g, "tintB": b, "baseR": wr, "baseG": wg, "baseB": wb, "rad": tileRadius - bw, "amp": 0.07, "u_fps": pulseFPS}}).Anchor(fill()))
	}
}

func tileHost(m Meta) string {
	switch {
	case m.Cloud != nil:
		return "cloud"
	case m.Host != "":
		return m.Host
	}
	return ""
}
