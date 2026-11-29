package main

import (
	"strings"
	"testing"
	"time"

	caution "github.com/nullentropy/caution"
)

func openView(open *Agent, d *Agent) *View {
	v := &View{hub: &Hub{Dispatcher: d}, cmd: caution.TextField(""), body: caution.Panel(),
		header: caution.Panel(), statsRow: caution.Panel(), compact: caution.Panel(), headBrand: caution.HStack()}
	v.shell = caution.Panel()
	v.body.Add(v.shell)
	v.header.Kids(v.headBrand, v.compact)
	v.focus = &focusView{v: v, a: open, node: caution.Panel(), composer: caution.Textarea(""), tray: newTray(v, "$panel")}
	v.shell.Add(v.focus.node)
	v.showDialog(caution.Panel())
	return v
}

func TestAskTheDispatcherInItsConversationKeepsItOpen(t *testing.T) {
	d := &Agent{}
	v := openView(d, d)
	v.focusCommand()
	if v.dialog != nil {
		t.Fatal("the dialog on top is still open")
	}
	if v.focus == nil || v.focus.a != d || v.shell.Parent() == nil {
		t.Fatal("the dispatcher's conversation was closed")
	}
}

func TestAskTheDispatcherInAnotherSessionGoesBackToTheBoard(t *testing.T) {
	v := openView(&Agent{}, &Agent{})
	v.focusCommand()
	if v.dialog != nil || v.focus != nil || v.shell.Parent() != nil {
		t.Fatal("the session and its dialog should both close")
	}
}

func TestCmdLInASessionStaysOnIt(t *testing.T) {
	a := &Agent{}
	v := openView(a, &Agent{})
	v.focusInput()
	if v.dialog != nil {
		t.Fatal("the dialog on top is still open")
	}
	if v.focus == nil || v.focus.a != a || v.shell.Parent() == nil {
		t.Fatal("the session was closed")
	}
}

func TestCmdLOnTheBoardStaysOnTheBoard(t *testing.T) {
	v := openView(&Agent{}, &Agent{})
	v.closeFocus()
	v.focusInput()
	if v.dialog != nil || v.focus != nil || v.shell.Parent() != nil {
		t.Fatal("the board should show with no dialog")
	}
}

func TestDispatcherLineIsAlwaysShownAndWrapsToTwoPlainLines(t *testing.T) {
	v := &View{hub: &Hub{Dispatcher: &Agent{}}}
	v.console = v.buildConsole()
	v.fitConsole(500, 800)
	say := func(text string) string {
		v.updateDispatcher(Snapshot{State: Ready, Entries: []Entry{{Kind: EntryUser, Text: "status?"}, {Kind: EntryAssistant, Text: text}}})
		return valueText(v.dLine)
	}
	oneLine := 2*dMsgPad + dMsgLine

	v.updateDispatcher(Snapshot{State: Ready})
	if got := valueText(v.dLine); got != "Dispatcher is idle" || v.dMsgH != oneLine {
		t.Fatalf("idle with no message: height %v, text %q", v.dMsgH, got)
	}

	if got := say("**Fixed.**  Run `go test`\n\n   again."); got != "Fixed. Run go test again." || v.dMsgH != oneLine {
		t.Fatalf("short message: height %v, text %q", v.dMsgH, got)
	}

	lines := strings.Split(say(strings.Repeat("The drive cuts out after forty two seconds. ", 40)), "\n")
	if len(lines) != dMsgMax || !strings.HasSuffix(lines[dMsgMax-1], "…") || v.dMsgH != 2*dMsgPad+dMsgMax*dMsgLine {
		t.Fatalf("long message: height %v, lines %q", v.dMsgH, lines)
	}
}

func TestHeaderDropsTrafficLightInsetInFullscreen(t *testing.T) {
	v := &View{native: true, headBrand: caution.HStack(), statsRow: caution.HStack(), compact: caution.RichText(), uiHead: caution.Panel()}
	lefts := func() []any {
		var out []any
		for _, n := range []*caution.Node{v.headBrand, v.statsRow, v.compact, v.uiHead} {
			out = append(out, n.Prop("anchors").(map[string]any)["left"])
		}
		return out
	}
	want := func(name string, l ...float64) {
		t.Helper()
		got := lefts()
		for i := range l {
			if got[i] != l[i] {
				t.Fatalf("%s: left anchors %v, want %v", name, got, l)
			}
		}
	}

	v.placeHeader()
	want("windowed", 92, 282, 282, 72)
	v.setFullscreen(true)
	want("fullscreen", 20, 210, 210, 0)
	v.setFullscreen(false)
	want("back to windowed", 92, 282, 282, 72)

	v.native = false
	v.placeHeader()
	want("not native", 20, 210, 210, 0)
}

func TestHeaderTitleSharesTheStatNumberLine(t *testing.T) {
	const trafficLightsY = 26
	v := &View{headBrand: caution.HStack(), statsRow: caution.HStack(), compact: caution.RichText()}
	v.header = caution.Panel().Kids(v.headBrand, v.statsRow)
	centre := func(n *caution.Node) any { return n.Prop("anchors").(map[string]any)["centerY"] }
	want := func(name string, brand, compact float64) {
		t.Helper()
		v.placeHeader()
		if centre(v.headBrand) != brand || centre(v.compact) != compact || centre(v.statsRow) != 0.0 {
			t.Fatalf("%s: brand %v, compact %v, stats %v; want %v, %v, 0", name,
				centre(v.headBrand), centre(v.compact), centre(v.statsRow), brand, compact)
		}
	}

	v.native = true
	if got := v.headerH(false)/2 + statNumberLineY; got != trafficLightsY {
		t.Fatalf("native stat number line at y=%v, traffic lights at y=%v", got, trafficLightsY)
	}
	want("native", statNumberLineY, statNumberLineY)
	v.setFullscreen(true)
	want("native fullscreen", statNumberLineY, statNumberLineY)
	v.statsRow.Remove()
	v.header.Add(v.compact)
	want("native focus", statNumberLineY, statNumberLineY)

	v.native = false
	want("browser focus", 0, 0)
	v.compact.Remove()
	v.header.Add(v.statsRow)
	want("browser", statNumberLineY, statNumberLineY)
}

func demoHeaderLayout(width, inset float64, slim bool) headerLayout {
	return headerLayout{width: width, inset: inset, slim: slim,
		titleW: textW(appName, 15, false), bigW: 3*(statW+statGap) + max(statW, textW("$0.34", 22, false)),
		compactW: spacedTextW("● Needs you 1     ● Working 5     $0.34", 12),
		limitWs:  []float64{160, 160}, projW: projSelW, chipW: 130,
		newLongW: buttonW("New session  ⌘N"), newShortW: buttonW(newShortText)}
}

func headerItems(s headerShow) int {
	n := 0
	for _, on := range []bool{s.bigStats, s.stats, s.brand, s.title, s.limits, s.projects, s.update, s.longNew, s.chip} {
		if on {
			n++
		}
	}
	return n
}

func TestHeaderNeverOverlapsAtAnyWidth(t *testing.T) {
	for _, inset := range []float64{0, 72} {
		for _, slim := range []bool{false, true} {
			prev := -1
			for w := 0.0; w <= 2000; w++ {
				l := demoHeaderLayout(w, inset, slim)
				s := l.fit()
				if !l.fits(s) && (s.brand || s.stats || s.longNew || s.projects || s.limits || s.update || s.chip) {
					t.Fatalf("inset %v slim %v width %v: %+v overlaps", inset, slim, w, s)
				}
				if n := headerItems(s); n < prev {
					t.Fatalf("inset %v slim %v width %v: shows %d items, one point narrower showed %d", inset, slim, w, n, prev)
				} else {
					prev = n
				}
			}
		}
	}
}

func TestHeaderCompactsStatsBeforeDroppingAnything(t *testing.T) {
	cases := []struct {
		w    float64
		want headerShow
	}{
		{1900, headerShow{bigStats: true, stats: true, brand: true, title: true, limits: true, projects: true, update: true, longNew: true}},
		{1320, headerShow{stats: true, brand: true, title: true, limits: true, projects: true, update: true, longNew: true}},
		{1100, headerShow{stats: true, brand: true, title: true, projects: true, update: true, longNew: true, chip: true}},
		{900, headerShow{stats: true, brand: true, title: true, update: true, longNew: true, chip: true}},
		{640, headerShow{stats: true, brand: true, update: true, chip: true}},
		{300, headerShow{brand: true}},
	}
	for _, c := range cases {
		if got := demoHeaderLayout(c.w, 72, false).fit(); got != c.want {
			t.Errorf("width %v: %+v, want %+v", c.w, got, c.want)
		}
	}
}

func TestANarrowHeaderFoldsEveryMeterAndThePickerIntoOneChip(t *testing.T) {
	for w := 0.0; w <= 2000; w++ {
		l := demoHeaderLayout(w, 72, false)
		s := l.fit()
		if !s.stats {
			continue
		}
		if !s.limits && !s.chip {
			t.Fatalf("width %v: the meters are gone and no chip stands in for them: %+v", w, s)
		}
		if !s.projects && !s.chip {
			t.Fatalf("width %v: the project picker is gone and no chip leads to it: %+v", w, s)
		}
	}
}

func TestTheChipShowsTheWorstMeter(t *testing.T) {
	all := map[string]Limits{
		"claude": {Five: 20, Week: 4, HasFive: true, HasWeek: true},
		"codex":  {Five: 61, Week: 96, HasFive: true, HasWeek: true},
	}
	label, used := worstLimit(all)
	if label != "Codex 7d" || used != 96 {
		t.Fatalf("worst meter %q at %v, want Codex 7d at 96", label, used)
	}
}

func TestMetersCarryTheirNumber(t *testing.T) {
	m := limitMeter("7d", "Weekly", 96, time.Time{})
	if got := strings.Join(nodeTexts(m), " "); !strings.Contains(got, "96%") {
		t.Fatalf("the meter reads %q, with no number", got)
	}
}

func TestOneWordPerStateEverywhere(t *testing.T) {
	for st := Stopped; st <= Background; st++ {
		if st == Starting {
			continue
		}
		if got, want := st.String(), stateWords[groupOf(st)]; got != want {
			t.Errorf("%d is %q in the enum and %q on the board", st, got, want)
		}
	}
	var keys []string
	for _, sc := range boardSections {
		keys = append(keys, sc.key)
		if sc.title != stateWords[sc.key] {
			t.Errorf("section %s is titled %q, the word is %q", sc.key, sc.title, stateWords[sc.key])
		}
	}
	spans := compactCounts(map[string]int{"need": 1, "work": 3, "done": 2})
	var line []string
	for _, sp := range spans {
		line = append(line, sp.Text)
	}
	got := strings.Join(line, "")
	for _, k := range []string{"need", "work", "done"} {
		if !strings.Contains(got, stateWords[k]) {
			t.Errorf("compact counts %q do not use %q", got, stateWords[k])
		}
	}
	if title := windowTitle(1); !strings.Contains(title, stateWords["need"]) {
		t.Errorf("window title %q does not use %q", title, stateWords["need"])
	}
	for _, k := range []string{"bg", "wait", "idle"} {
		if stateHelp[k] == "" {
			t.Errorf("%s (%q) has no explanation", k, stateWords[k])
		}
	}
}

func TestBackgroundEndedAndWaitingSectionsExplainThemselves(t *testing.T) {
	v := &View{}
	v.buildBoard()
	for _, s := range v.sections {
		if stateHelp[s.key] == "" {
			continue
		}
		if tip, _ := s.head.Prop("tip").(string); tip != stateHelp[s.key] {
			t.Errorf("the %s header tips %q, want %q", s.title, tip, stateHelp[s.key])
		}
	}
}

func TestTheEmptyBoardOffersTheShortcutsList(t *testing.T) {
	v := &View{hub: newHub(nil, ""), cmd: caution.TextField("")}
	if got := strings.Join(nodeTexts(v.buildEmpty()), " "); !strings.Contains(got, "Shortcuts") {
		t.Fatalf("the empty board never mentions the shortcuts: %q", got)
	}
}

func TestTheConsoleOffersTheShortcutsList(t *testing.T) {
	v := &View{hub: &Hub{Dispatcher: &Agent{}}}
	c := v.buildConsole()
	if got := strings.Join(nodeTexts(c), " "); !strings.Contains(got, "Shortcuts") {
		t.Fatalf("the board's console never mentions the shortcuts: %q", got)
	}
}
