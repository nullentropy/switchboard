package main

import (
	"fmt"
	"maps"
	"runtime"
	"slices"
	"strings"
	"sync"

	caution "github.com/nullentropy/caution"
	"github.com/nullentropy/caution/wire"
)

var liveKeys = struct {
	sync.Mutex
	m keymap
}{m: newKeymap(nil)}

var allowLabel, denyLabel, alwaysLabel = answerLabels(newKeymap(nil))

func answerLabels(m keymap) (string, string, string) {
	l := func(word, id string) string {
		if k := m.menuKey(id); k != "" {
			return word + "  " + comboLabel(k)
		}
		return word
	}
	return l("Allow", "allow"), l("Deny", "deny"), l("Always", "always")
}

func useKeys(m keymap) {
	liveKeys.Lock()
	liveKeys.m = m
	allowLabel, denyLabel, alwaysLabel = answerLabels(m)
	liveKeys.Unlock()
	reservedKeys.Lock()
	reservedKeys.m = map[string]bool{}
	reservedKeys.Unlock()
	order, _ := m.combos()
	for _, c := range order {
		reserveKey(c)
	}
}

func currentKeys() keymap {
	liveKeys.Lock()
	defer liveKeys.Unlock()
	return liveKeys.m
}

func keyLabel(id string) string { return currentKeys().label(id) }

func tipKey(id string) string {
	m := currentKeys()
	if k := m.menuKey(id); k != "" {
		return comboLabel(k)
	}
	return m.label(id)
}

func withKey(text, id string) string {
	if k := tipKey(id); k != "" {
		return text + " (" + k + ")"
	}
	return text
}

func editHint() string {
	if k := tipKey("edit"); k != "" {
		return " (" + k + " edits the newest)"
	}
	return ""
}

func showAllTip() string {
	m := currentKeys()
	var ks []string
	for _, id := range []string{"allow", "always"} {
		if k := m.keys[id]; len(k) > 0 {
			ks = append(ks, comboLabel(k[0]))
		}
	}
	if len(ks) == 0 {
		return "Show the whole command."
	}
	verb := " wait"
	if len(ks) == 1 {
		verb = " waits"
	}
	return "Show the whole command. " + strings.Join(ks, " and ") + verb + " until you have seen it."
}

func inboxHints() *caution.StackNode {
	var hs [][2]string
	for _, h := range [][2]string{{"allow", "allow"}, {"deny", "deny"}, {"always", "always"}, {"need", "next"}, {"open", "open"}} {
		if k := keyLabel(h[0]); k != "" {
			hs = append(hs, [2]string{k, h[1]})
		}
	}
	return hints(hs)
}

func (v *View) km() keymap { return newKeymap(v.set.Keys) }

func (v *View) keyLabel(id string) string { return v.km().label(id) }

func (v *View) bindKeys() {
	for _, off := range v.keyOffs {
		off()
	}
	v.keyOffs = nil
	m := v.km()
	useKeys(m)
	order, by := m.combos()
	for _, c := range order {
		ids := by[c]
		v.keyOffs = append(v.keyOffs, v.s.OnShortcut(c, func() { v.runKey(ids) }))
	}
}

func (v *View) rebindKeys() {
	v.bindKeys()
	v.s.SetMenu(v.menus()...)
	v.bindScriptKeys()
}

func (v *View) runKey(ids []string) {
	if slices.Contains(ids, "back") {
		v.escape()
		return
	}
	var scope keyScope
	switch {
	case v.tour != nil:
		return
	case v.review != nil:
		scope = scopeReview
	case v.termOpen() || v.browserOpen():
		return
	default:
		scope = scopeApp
	}
	m := v.km()
	app, rev := v.keyRuns(), v.reviewRuns()
	for _, id := range ids {
		if a, ok := m.action(id); !ok || a.scope&scope == 0 {
			continue
		}
		if f := rev[id]; scope == scopeReview && f != nil {
			f(v.review)
			return
		}
		if f := app[id]; f != nil {
			f()
			return
		}
	}
}

func (v *View) keyRuns() map[string]func() {
	r := map[string]func(){
		"palette":    v.openPalette,
		"search":     v.openSearch,
		"new":        v.openNew,
		"write":      v.focusInput,
		"dispatcher": v.goToDispatcher,
		"all":        v.closeFocus,
		"settings":   v.openSettings,
		"zoomIn":     func() { v.zoomBy(1) },
		"zoomOut":    func() { v.zoomBy(-1) },
		"zoomReset":  func() { v.zoomBy(0) },
		"shortcuts":  v.openShortcuts,
		"next":       func() { v.step(1) },
		"prev":       func() { v.step(-1) },
		"up":         func() { v.arrow("up") },
		"down":       func() { v.arrow("down") },
		"left":       func() { v.arrow("left") },
		"right":      func() { v.arrow("right") },
		"open":       v.openSelected,
		"need":       v.nextWaiting,
		"allow":      func() { v.answer(true, false) },
		"always":     func() { v.answer(true, true) },
		"deny":       func() { v.answer(false, false) },
		"interrupt":  v.interruptTarget,
		"edit":       v.editNewestQueued,
		"sendNow":    v.sendQueuedNow,
		"rename":     v.renameTarget,
		"remove":     v.removeTarget,
		"review":     v.reviewTarget,
		"find":       v.openFind,
		"findNext":   func() { v.stepFind(1) },
		"findPrev":   func() { v.stepFind(-1) },
		"term":       v.openTerm,
		"changes":    v.toggleChanges,
		"hyprfocus":  v.toggleHyprfocus,
		"noteNext":   func() { v.nextNote(1) },
		"notePrev":   func() { v.nextNote(-1) },
	}
	for i := range settingsTabs {
		r[fmt.Sprintf("tab%d", i+1)] = func() { v.pickSettingsTab(i) }
	}
	return r
}

func (v *View) reviewRuns() map[string]func(*reviewView) {
	return map[string]func(*reviewView){
		"rvNext":     func(rv *reviewView) { rv.step(1) },
		"rvPrev":     func(rv *reviewView) { rv.step(-1) },
		"rvFileNext": func(rv *reviewView) { rv.stepFile(1) },
		"rvFilePrev": func(rv *reviewView) { rv.stepFile(-1) },
		"rvComment":  (*reviewView).comment,
		"rvSplit":    func(rv *reviewView) { rv.setSplit(!v.reviewSplit) },
		"rvWhole":    (*reviewView).toggleWhole,
		"rvNoteNext": func(rv *reviewView) { rv.nextCard(1) },
		"rvNotePrev": func(rv *reviewView) { rv.nextCard(-1) },
		"rvAsk":      func(rv *reviewView) { rv.pane.focus() },
	}
}

func (v *View) arrow(dir string) {
	if v.focus != nil {
		switch dir {
		case "up":
			v.step(-1)
		case "down":
			v.step(1)
		}
		return
	}
	if v.uiSlot("board") != nil {
		if dir == "up" || dir == "left" {
			v.move(-1)
		} else {
			v.move(1)
		}
		return
	}
	rows, list := v.navRows()
	cur := slices.Index(list, v.sel)
	if next := gridMove(rows, cur, dir); next >= 0 && next != cur {
		v.selectSession(list[next])
	}
}

func (v *View) navRows() ([]navRow, []*Agent) {
	var rows []navRow
	var list []*Agent
	for _, s := range v.sections {
		var in []int
		for _, a := range v.shown {
			if t := v.tiles[a]; t == nil || groupOf(t.state) != s.key {
				continue
			}
			if s.inbox && len(in) == 5 {
				break
			}
			in = append(in, len(list))
			list = append(list, a)
		}
		cols := v.cols
		switch {
		case s.inbox:
			cols = 1
		case miniGroup(s.key):
			cols = v.cols + 1
		}
		for i := 0; i < len(in); i += cols {
			rows = append(rows, navRow{in[i:min(i+cols, len(in))], cols})
		}
	}
	return rows, list
}

func (v *View) openShortcuts() {
	m := v.km()
	body := caution.VStack().Gap(10).Align("stretch").Pad(24).Anchor(caution.A{Left: px(0), Right: px(0), Top: px(0)})
	for _, g := range keyGroups {
		rows := caution.Grid([]caution.GridCol{{Fixed: 130}, {Grow: 1, Align: "stretch"}}).ColGap(14).RowGap(10)
		n := 0
		for _, a := range m.acts {
			if a.group != g || len(m.keys[a.id]) == 0 {
				continue
			}
			n++
			rows.Add(caution.HStack().Kids(kbd(m.label(a.id))))
			rows.Add(caution.Label(a.title).FontSize(13).Color("$inkDim").Wrap())
		}
		if n > 0 {
			body.Add(caution.Label(strings.ToUpper(g)).FontSize(11).Weight(650).Color("$inkFaint"))
			body.Add(rows)
		}
	}
	if keys := scriptKeyItems(v); len(keys) > 0 {
		rows := caution.Grid([]caution.GridCol{{Fixed: 130}, {Grow: 1, Align: "stretch"}}).ColGap(14).RowGap(10)
		for _, it := range keys {
			rows.Add(caution.HStack().Kids(kbd(comboLabel(normCombo(it.name)))))
			rows.Add(caution.Label(it.label).FontSize(13).Color("$inkDim").Wrap())
		}
		body.Add(caution.Label("SCRIPT KEYS").FontSize(11).Weight(650).Color("$inkFaint"))
		body.Add(rows)
	}
	_, vh := v.bodySize()
	v.showDialog(caution.Dialog("Keyboard shortcuts").CardSize(560, min(760, vh-2*setMargin)).Kids(
		caution.Scroll().Anchor(caution.A{Left: px(0), Right: px(0), Top: px(0), Bottom: px(setFootH)}).Kids(body),
		caution.Panel().Height(1).Bg("$edgeSoft").Anchor(caution.A{Left: px(0), Right: px(0), Bottom: px(setFootH)}),
		caution.Button("Change shortcuts").Anchor(caution.A{Left: px(20), Bottom: px(14)}).OnClick(v.openShortcutSettings),
		caution.Button("Done").Primary().Anchor(caution.A{Right: px(20), Bottom: px(14)}).OnClick(v.closeDialog),
	))
}

func (v *View) openShortcutSettings() {
	v.closeDialog()
	v.openSettings()
	if v.settings != nil {
		v.settings.pick(settingsTabIndex("Shortcuts"))
	}
}

func scriptKeyItems(v *View) []scriptItem {
	var out []scriptItem
	for _, it := range v.hub.scripts.menu() {
		if it.kind == "key" {
			out = append(out, it)
		}
	}
	return out
}

func shortcutsShape(v *View) string {
	var b strings.Builder
	for _, it := range scriptKeyItems(v) {
		fmt.Fprintf(&b, "%s=%s;", it.name, it.label)
	}
	return b.String()
}

type keyEditor struct {
	id    string
	idx   int
	mods  map[string]bool
	field *caution.TextFieldNode
	msg   *caution.LabelNode
	extra *caution.StackNode
	box   *caution.StackNode
	rec   *caution.ButtonNode
	paint []func()
	on    bool
}

type keyRowUI struct {
	box   *caution.StackNode
	note  *caution.LabelNode
	ctrl  *caution.StackNode
	editr *keyEditor
}

func (p *settingsPane) shortcuts() {
	v := p.s.v
	p.row("Reset all", "Put every shortcut back to its default.", caution.Button("Reset all").OnClick(func() {
		go v.hub.UpdateSettings(func(s *Settings) { s.Keys = nil })
	}))
	m := v.km()
	for _, g := range keyGroups {
		p.section(g, "")
		for _, a := range m.acts {
			if a.group == g {
				p.keyRow(a)
			}
		}
	}
	items := scriptKeyItems(v)
	p.section("Script keys", "Your scripts set these. Change them in the script.")
	if len(items) == 0 {
		p.row("None yet", "", caution.Panel())
	}
	for _, it := range items {
		c := normCombo(it.name)
		note := ""
		if u := m.users(c, ""); len(u) > 0 {
			a, _ := m.action(u[0])
			note = "Not bound. " + a.title + " uses this key."
		}
		p.row(it.label, note, kbd(comboLabel(c)))
	}
}

func (p *settingsPane) keyRow(a keyAction) {
	r := &keyRowUI{
		note: caution.Label("").FontSize(12).Color("$stFail").Wrap(),
		ctrl: caution.HStack().Gap(6).Align("center"),
	}
	text := caution.VStack().Gap(3).Align("stretch").Kids(caution.Label(a.title).FontSize(13).Color("$ink").Wrap(), r.note)
	r.box = caution.VStack().Pad(12).Gap(10).Align("stretch").Kids(
		caution.Grid([]caution.GridCol{{Grow: 1, Align: "stretch"}, {Align: "end"}}).ColGap(16).Kids(text, r.ctrl))
	p.body.Add(caution.Panel().Height(1).Bg("$edgeSoft"))
	p.body.Add(r.box)
	sync := func(set Settings) { p.syncKeyRow(r, a, newKeymap(set.Keys)) }
	p.syncs = append(p.syncs, sync)
	sync(p.set)
}

func (p *settingsPane) syncKeyRow(r *keyRowUI, a keyAction, m keymap) {
	keys := m.keys[a.id]
	var kids []caution.Node
	var seen []string
	for i, k := range keys {
		if slices.Contains(seen, comboLabel(k)) {
			continue
		}
		seen = append(seen, comboLabel(k))
		chip := kbd(comboLabel(k))
		if !a.fixed {
			chip.Add(caution.Glass().HoverFill("$hover").Anchor(fill()).Tip("Change").
				OnPick(func(_, _ float64, _ caution.Node) { p.editKey(r, a, i) }))
		}
		kids = append(kids, chip)
	}
	if len(keys) == 0 {
		kids = append(kids, caution.Label("None").FontSize(12).Color("$inkFaint"))
	}
	if !a.fixed {
		kids = append(kids, caution.Button("Record").OnClick(func() { p.editKey(r, a, -1) }))
		if m.changed(a.id) {
			v := p.s.v
			kids = append(kids, iconButton(icRetry, "Reset to "+orNone(newKeymap(nil).label(a.id)), func() {
				over := v.km().with(a.id, a.keys)
				go v.hub.UpdateSettings(func(s *Settings) { s.Keys = over })
			}))
		}
	}
	r.ctrl.SetKids(kids...)
	note := ""
	for _, u := range m.conflicts()[a.id] {
		o, _ := m.action(u)
		note = "Also used by " + o.title + "."
	}
	r.note.SetText(note)
	r.note.Hidden(note == "")
	p.closeEditor(r)
}

func (p *settingsPane) closeEditor(r *keyRowUI) {
	if r.editr == nil {
		return
	}
	p.s.stopCapture()
	r.editr.box.Remove()
	r.editr = nil
}

func (s *settingsView) stopCapture() {
	if s.capCancel != nil {
		s.capCancel()
		s.capCancel = nil
	}
}

func orNone(s string) string {
	if s == "" {
		return "none"
	}
	return s
}

type modChip struct{ name, label string }

func modChips() []modChip {
	if runtime.GOOS == "darwin" {
		return []modChip{{"cmd", "⌘"}, {"ctrl", "⌃"}, {"alt", "⌥"}, {"shift", "⇧"}}
	}
	return []modChip{{"ctrl", "Ctrl"}, {"alt", "Alt"}, {"shift", "Shift"}}
}

func (p *settingsPane) editKey(r *keyRowUI, a keyAction, idx int) {
	for _, other := range p.keyRows {
		p.closeEditor(other)
	}
	m := p.s.v.km()
	e := &keyEditor{id: a.id, idx: idx, mods: map[string]bool{}}
	cur := ""
	if idx >= 0 && idx < len(m.keys[a.id]) {
		parts := strings.Split(m.keys[a.id][idx], "+")
		for _, mod := range parts[:len(parts)-1] {
			e.mods[mod] = true
		}
		cur = parts[len(parts)-1]
		if g, ok := keyGlyphs[cur]; ok {
			cur = g
		}
	}
	e.field = caution.TextField(cur).Placeholder("Key").FontSize(13)
	e.field.Base().Width(120)
	e.msg = caution.Label("").FontSize(12).Color("$inkFaint").Wrap()
	e.extra = caution.HStack().Gap(6).Align("center")
	e.rec = caution.Button("Record").OnClick(func() { p.record(r, e, a) })
	row := caution.HStack().Gap(6).Align("center").Kids(e.rec)
	for _, mc := range modChips() {
		chip := caution.Panel().Width(max(30, textW(mc.label, 12, false)+18)).Height(28).Radius(6).Border("$edgeSoft", 1)
		label := caution.Label(mc.label).FontSize(12).Anchor(caution.A{CenterX: px(0), CenterY: px(0)})
		paint := func() {
			if e.mods[mc.name] {
				chip.Bg("$accent")
				label.Color("#ffffff")
			} else {
				chip.Bg("$panelAlt")
				label.Color("$inkDim")
			}
		}
		paint()
		e.paint = append(e.paint, paint)
		chip.Kids(label, caution.Glass().HoverFill("$hover").Anchor(fill()).OnPick(func(_, _ float64, _ caution.Node) {
			e.mods[mc.name] = !e.mods[mc.name]
			paint()
			p.previewKey(e, a)
		}))
		row.Add(chip)
	}
	save := func() { p.saveKey(r, e, a) }
	e.field.OnInput(func(string) { p.previewKey(e, a) })
	e.field.OnSubmit(func(string) { save() })
	row.Add(e.field)
	row.Add(caution.Button("Save").Primary().OnClick(save))
	if idx >= 0 {
		row.Add(caution.Button("Remove key").OnClick(func() {
			keys := replaceKey(m.keys[a.id], idx, "")
			p.applyKeys(p.s.v.km().with(a.id, keys))
		}))
	}
	row.Add(caution.Button("Cancel").OnClick(func() { p.closeEditor(r) }))
	e.box = caution.VStack().Gap(8).Align("stretch").Kids(row, e.msg, e.extra)
	r.editr = e
	r.box.Add(e.box)
	p.keyRows = append(p.keyRows, r)
	p.record(r, e, a)
}

func (p *settingsPane) record(r *keyRowUI, e *keyEditor, a keyAction) {
	s := p.s
	s.stopCapture()
	e.rec.SetLabel("Press a shortcut").Primary()
	e.on = true
	e.extra.Clear()
	e.msg.SetText("Press the new shortcut, or click the key field to set it by hand.").Color("$inkFaint")
	cancel := s.v.s.CaptureShortcut(func(chord string) {
		s.capCancel = nil
		e.on = false
		e.rec.SetLabel("Record").Primary(false)
		if chord == "" || r.editr != e {
			p.previewKey(e, a)
			return
		}
		e.setChord(chord)
		p.saveKey(r, e, a)
	})
	if e.on {
		s.capCancel = cancel
	}
}

func (e *keyEditor) setChord(chord string) {
	parts := strings.Split(normCombo(chord), "+")
	clear(e.mods)
	for _, m := range parts[:len(parts)-1] {
		e.mods[m] = true
	}
	key := parts[len(parts)-1]
	if g, ok := keyGlyphs[key]; ok {
		key = g
	}
	e.field.SetValueNow(key)
	for _, paint := range e.paint {
		paint()
	}
}

func (e *keyEditor) combo() (string, bool) {
	key, ok := parseKeyName(valueOf(e.field))
	if !ok {
		return "", false
	}
	var parts []string
	for _, mc := range []string{"cmd", "ctrl", "alt", "shift"} {
		if e.mods[mc] {
			parts = append(parts, mc)
		}
	}
	c, err := wire.Combo(strings.Join(append(parts, key), "+"))
	return c, err == nil
}

func (p *settingsPane) previewKey(e *keyEditor, a keyAction) {
	e.extra.Clear()
	e.msg.Color("$inkFaint")
	c, ok := e.combo()
	if !ok {
		e.msg.SetText("Type one key, such as K, 7, / or Up, and pick the modifiers.")
		return
	}
	note, err := checkKey(a.keys, c)
	switch {
	case err != nil:
		e.msg.SetText(err.Error()).Color("$stFail")
	case note != "":
		e.msg.SetText(comboLabel(c) + ". " + note)
	default:
		e.msg.SetText(comboLabel(c) + ".")
	}
}

func (p *settingsPane) saveKey(r *keyRowUI, e *keyEditor, a keyAction) {
	v := p.s.v
	c, ok := e.combo()
	if !ok {
		p.previewKey(e, a)
		return
	}
	if _, err := checkKey(a.keys, c); err != nil {
		p.previewKey(e, a)
		return
	}
	m := v.km()
	keys := replaceKey(m.keys[a.id], e.idx, c)
	var who []string
	for _, u := range m.users(c, a.id) {
		o, _ := m.action(u)
		who = append(who, o.title)
	}
	for _, it := range scriptKeyItems(v) {
		if normCombo(it.name) == c {
			who = append(who, "the script key "+it.label)
		}
	}
	if len(who) == 0 {
		p.applyKeys(m.with(a.id, keys))
		return
	}
	e.msg.SetText(comboLabel(c) + " is used by " + strings.Join(who, " and ") + ".").Color("$stFail")
	e.extra.SetKids(caution.Button("Replace").Primary().OnClick(func() { p.applyKeys(v.km().take(a.id, c, keys)) }))
}

func (p *settingsPane) applyKeys(over map[string][]string) {
	if len(over) == 0 {
		over = nil
	}
	over = maps.Clone(over)
	go p.s.v.hub.UpdateSettings(func(s *Settings) { s.Keys = over })
}
