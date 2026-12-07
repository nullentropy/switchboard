package main

import (
	"bytes"
	"encoding/base64"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"log"
	"slices"
	"strings"
	"sync"
	"unicode"

	caution "github.com/nullentropy/caution"

	"switchboard/opmem"
)

const (
	badgeMaxW = 30.0
	opSelW    = 150.0
)

type badgeImg struct {
	url  string
	w, h int
}

var badgeCache = struct {
	sync.Mutex
	m map[[2]any]badgeImg
}{m: map[[2]any]badgeImg{}}

func operatorRGB(set Settings, o Operator) color.NRGBA {
	ink := operatorInk(o)
	v := hexRGB(ink)
	if tok, ok := strings.CutPrefix(ink, "$"); ok {
		v = hexRGB(themeTokens(set, set.Theme)[tok])
	}
	return color.NRGBA{uint8(v[0]*255 + 0.5), uint8(v[1]*255 + 0.5), uint8(v[2]*255 + 0.5), 255}
}

func spriteBadge(set Settings, name string, col color.NRGBA) badgeImg {
	sp, _ := spriteNamed(set, name)
	var c canvas
	sp.paint(&c, sp.still)
	key := [2]any{c, col}
	badgeCache.Lock()
	defer badgeCache.Unlock()
	if b, ok := badgeCache.m[key]; ok {
		return b
	}
	x0, y0, x1, y1 := spriteW, spriteH, -1, -1
	for y := range spriteH {
		for x := range spriteW {
			if c[y][x] != 0 {
				x0, y0, x1, y1 = min(x0, x), min(y0, y), max(x1, x), max(y1, y)
			}
		}
	}
	if x1 < 0 {
		x0, y0, x1, y1 = 0, 0, spriteH-1, spriteH-1
		for y := range spriteH {
			for x := range spriteH {
				c[y][x] = '#'
			}
		}
	}
	w, h := x1-x0+1, y1-y0+1
	img := image.NewNRGBA(image.Rect(0, 0, w*spriteScale, h*spriteScale))
	for y := range h {
		for x := range w {
			if c[y0+y][x0+x] == 0 {
				continue
			}
			for dy := range spriteScale {
				for dx := range spriteScale {
					img.SetNRGBA(x*spriteScale+dx, y*spriteScale+dy, col)
				}
			}
		}
	}
	var buf bytes.Buffer
	png.Encode(&buf, img)
	b := badgeImg{"data:image/png;base64," + base64.StdEncoding.EncodeToString(buf.Bytes()), w, h}
	badgeCache.m[key] = b
	return b
}

func operatorKey(set Settings, id string) (Operator, string) {
	o, ok := set.operator(id)
	if !ok {
		return Operator{}, ""
	}
	return o, fmt.Sprintf("%s|%s|%s|%v", o.ID, o.Name, o.Sprite, operatorRGB(set, o))
}

func (v *View) operatorBadge(o Operator, h float64) *caution.Node {
	id := o.ID
	var mark *caution.Node
	w := h
	if o.Sprite == "" {
		d := h * 0.6
		mark = caution.Panel().W(d).H(d).Radius(d / 2).Bg(operatorInk(o)).Anchor(caution.A{CenterX: px(0), CenterY: px(0)})
	} else {
		b := spriteBadge(v.set, o.Sprite, operatorRGB(v.set, o))
		w = min(h*float64(b.w)/float64(b.h), badgeMaxW)
		mark = caution.Image(b.url).Fit(caution.FitContain).Anchor(fill())
	}
	return caution.Panel().W(w).H(h).Kids(
		mark,
		caution.Glass().Anchor(fill()).Tip("Open "+o.Name+"'s page").OnPick(func(_, _ float64, _ *caution.Node) { v.openOperator(id) }),
	)
}

func (v *View) operatorTag(o Operator, size float64, clipAt int) *caution.Node {
	return caution.HStack().Gap(5).Align("center").Kids(
		v.operatorBadge(o, size),
		caution.Label(clip(o.Name, clipAt)).FontSize(size).Weight(600).Color(operatorInk(o)),
	)
}

type opSlot struct {
	box  *caution.Node
	key  string
	size float64
	clip int
}

func newOpSlot(size float64, clipAt int) *opSlot {
	return &opSlot{box: caution.HStack(), size: size, clip: clipAt}
}

func (s *opSlot) show(v *View, id string) {
	o, key := operatorKey(v.set, id)
	if key == s.key {
		return
	}
	s.key = key
	s.box.Clear()
	if key != "" {
		s.box.Kids(caution.Panel().W(s.size/2), v.operatorTag(o, s.size, s.clip))
	}
}

func (s *opSlot) after(title *caution.Node) *caution.Node {
	return caution.HStack().Align("center").Kids(title, s.box)
}

func (v *View) syncOperatorUI() {
	for a, t := range v.tiles {
		t.op.show(v, t.snap.Meta.Operator)
		t.miniOp.show(v, t.snap.Meta.Operator)
		if r := v.rows[a]; r != nil {
			r.op.show(v, t.snap.Meta.Operator)
		}
	}
	if f := v.focus; f != nil && f.a != v.hub.Dispatcher {
		f.op.show(v, f.a.Snapshot().Meta.Operator)
	}
	if on := len(v.set.Operators) > 0; on != v.opMenus {
		v.opMenus = on
		for a, t := range v.tiles {
			ctx := v.sessionMenu(a)
			t.node.Context(ctx...)
			t.mini.Context(ctx...)
			if r := v.rows[a]; r != nil {
				r.node.Context(ctx...)
			}
		}
		if f := v.focus; f != nil && f.a != v.hub.Dispatcher {
			f.head.Context(v.sessionMenu(f.a)...)
		}
	}
	v.syncOperators()
}

func (v *View) syncOperators() {
	if v.opBox == nil {
		return
	}
	ops := v.set.Operators
	if v.opOnly != "" {
		if _, ok := v.set.operator(v.opOnly); !ok {
			v.opOnly = ""
			v.layoutBoard()
		}
	}
	var keys []string
	for _, o := range ops {
		keys = append(keys, o.ID+"\x00"+o.Name)
	}
	key := strings.Join(keys, "\x01")
	if key == v.opSelKey && v.opSel != nil {
		v.opSel.SetSelected(v.opIndex())
		return
	}
	v.opSelKey = key
	v.opBox.Clear()
	v.opSel = nil
	if len(ops) == 0 {
		return
	}
	v.opSel = v.operatorSelect().Tip("Show one operator's sessions")
	v.opBox.Add(v.opSel.W(opSelW))
}

func (v *View) operatorSelect() *caution.Node {
	ops := v.set.Operators
	opts := []string{"All operators"}
	for _, o := range ops {
		opts = append(opts, o.Name)
	}
	return caution.Select(opts, v.opIndex()).OnSelect(func(i int) {
		v.opOnly = ""
		if i > 0 && i <= len(ops) {
			v.opOnly = ops[i-1].ID
		}
		v.layoutBoard()
		if v.opSel != nil {
			v.opSel.SetSelected(v.opIndex())
		}
	})
}

func (v *View) opIndex() int {
	if i := slices.IndexFunc(v.set.Operators, func(o Operator) bool { return o.ID == v.opOnly }); i >= 0 && v.opOnly != "" {
		return i + 1
	}
	return 0
}

func (v *View) filterOperator(id string) {
	if v.opOnly == id {
		id = ""
	}
	v.opOnly = id
	v.layoutBoard()
	if v.opSel != nil {
		v.opSel.SetSelected(v.opIndex())
	}
}

func (v *View) openSession() *Agent {
	if v.focus != nil && v.focus.a != v.hub.Dispatcher {
		return v.focus.a
	}
	return nil
}

func (v *View) openSendTo(src *Agent, opID string) {
	ops := v.set.Operators
	if len(ops) == 0 {
		return
	}
	pick := max(slices.IndexFunc(ops, func(o Operator) bool { return o.ID == opID }), 0)
	var names []string
	for _, o := range ops {
		names = append(names, o.Name)
	}
	sel := caution.Select(names, pick).OnSelect(func(i int) { pick = i })
	title, hint := "Send to an operator", "What should they do?"
	srcID := ""
	if src != nil {
		m := src.Snapshot().Meta
		srcID = m.ID
		title = "Hand off " + clip(m.Title, 36)
		hint = "Optional. Leave empty to carry on where it stopped."
	}
	field := caution.Textarea("").Rows(3).OnInput(func(string) {}).Placeholder(hint)
	errL := caution.Label("").FontSize(12).Color("$stFail")
	send := func() {
		text := strings.TrimSpace(valueOf(field))
		if text == "" && src == nil {
			errL.SetText("Write what they should do.")
			return
		}
		msg := runAsMessage(ops[pick].Name, srcID, text)
		v.closeDialog()
		go v.hub.Dispatcher.Send(msg)
	}
	lbl := func(s string) *caution.Node { return caution.Label(s).FontSize(13).Color("$inkDim") }
	v.showDialog(caution.Dialog(title).CardSize(460, 280).Kids(
		caution.VStack().Gap(8).Align("stretch").Anchor(caution.A{Left: px(20), Right: px(20), Top: px(16)}).Kids(
			lbl("Operator"), sel.W(220),
			lbl("Instruction"), field.H(72),
			errL,
		),
		caution.HStack().Gap(8).Anchor(caution.A{Right: px(20), Bottom: px(20)}).Kids(
			caution.Button("Cancel").OnClick(v.closeDialog),
			caution.Button("Send").Primary().OnClick(send),
		),
	))
	field.Focus()
}

func (v *View) operatorPaletteItems() []paletteItem {
	var items []paletteItem
	src := v.openSession()
	for _, o := range v.set.Operators {
		id := o.ID
		items = append(items, paletteItem{"Send to " + o.Name, "", icSend, func() { v.openSendTo(src, id) }, "Operators"})
	}
	return items
}

func atOperator(text string, ops []Operator) (Operator, string, bool) {
	t := strings.TrimLeftFunc(text, unicode.IsSpace)
	if !strings.HasPrefix(t, "@") {
		return Operator{}, "", false
	}
	t = t[1:]
	longest, longestLen := Operator{}, -1
	for _, o := range ops {
		name := strings.TrimSpace(o.Name)
		if name == "" || len(name) <= longestLen || len(t) < len(name) || !strings.EqualFold(t[:len(name)], name) {
			continue
		}
		if rest := t[len(name):]; rest != "" && !unicode.IsSpace(rune(rest[0])) && !strings.ContainsRune(",:", rune(rest[0])) {
			continue
		}
		longest, longestLen = o, len(name)
	}
	if longestLen < 0 {
		return Operator{}, "", false
	}
	return longest, strings.TrimSpace(strings.TrimLeft(t[longestLen:], ",:")), true
}

func (v *View) routeOperator(text string) string {
	o, rest, ok := atOperator(text, v.set.Operators)
	if !ok {
		return text
	}
	src := ""
	if a := v.openSession(); a != nil {
		src = a.Snapshot().Meta.ID
	}
	return runAsMessage(o.Name, src, rest)
}

type barPicker struct {
	v     *View
	panel *caution.Node
	list  *caution.Node
	value string
	items []Operator
	rows  []*caution.Node
	hi    int
}

func newBarPicker(v *View) *barPicker {
	p := &barPicker{v: v}
	p.list = caution.VStack().Gap(0).Pad(4).Align("stretch").NoFade().Anchor(caution.A{Left: px(0), Right: px(0), Top: px(0)})
	p.panel = caution.Panel().Dock("bottom").H(0).Bg("$panel").Clips().Kids(
		caution.Panel().H(1).Bg("$edgeSoft").Anchor(caution.A{Left: px(0), Right: px(0), Top: px(0)}),
		caution.Scroll().NoFade().Anchor(fill()).Kids(p.list))
	v.cmd.NavKeys(false).OnNav(p.nav).OnDismiss(func() { p.show(nil) }).OnTab(p.tab)
	return p
}

func (p *barPicker) input(value string) {
	p.value = value
	_, q, ok := mentionToken(value, -1)
	if !ok {
		p.show(nil)
		return
	}
	q = strings.ToLower(q)
	var hits []Operator
	for _, o := range p.v.set.Operators {
		if strings.HasPrefix(strings.ToLower(o.Name), q) {
			hits = append(hits, o)
		}
	}
	p.show(hits)
}

func (p *barPicker) show(items []Operator) {
	p.items, p.rows, p.hi = items, p.rows[:0], 0
	p.list.Clear()
	p.v.cmd.NavKeys(len(items) > 0)
	if len(items) == 0 {
		p.panel.H(0)
		return
	}
	for i, o := range items {
		o := o
		row := caution.Panel().H(28).Radius(6).NoFade().Kids(
			caution.HStack().Gap(10).Align("center").Anchor(caution.A{Left: px(12), Right: px(12), CenterY: px(0)}).Kids(
				p.v.operatorTag(o, 13, 24),
				caution.Label(oneLine(o.Specialty)).FontSize(12).Color("$inkFaint").Clips().Fill(1),
			),
			caution.Glass().HoverFill("$hover").Anchor(fill()).OnPick(func(_, _ float64, _ *caution.Node) { p.pick(o, -1) }),
		)
		if i == 0 {
			row.Bg("$control")
		}
		p.list.Add(row)
		p.rows = append(p.rows, row)
	}
	p.panel.H(float64(min(len(items), 6))*28 + 9)
}

func (p *barPicker) nav(d int) {
	if len(p.rows) == 0 {
		return
	}
	p.rows[p.hi].Bg("")
	p.hi = stepIndex(p.hi, d, len(p.rows))
	p.rows[p.hi].Bg("$control").Reveal()
}

func (p *barPicker) pick(o Operator, caret int) {
	val := insertMention(p.value, caret, o.Name)
	p.value = val
	p.v.cmd.SetValueNow(val)
	p.v.cmd.Focus()
	p.show(nil)
	p.v.keepBarDraft()
}

func (p *barPicker) tab(_ bool, value string, caret int) bool {
	p.value = value
	if len(p.items) == 0 {
		return false
	}
	if _, _, ok := mentionToken(value, caret); !ok {
		return false
	}
	p.pick(p.items[p.hi], caret)
	return true
}

func (p *barPicker) open(value string) bool {
	if len(p.items) == 0 {
		return false
	}
	_, q, ok := mentionToken(value, -1)
	alreadyComplete := len(p.items) == 1 && strings.EqualFold(p.items[0].Name, q)
	return ok && !alreadyComplete
}

func (f *focusView) loadMemory(s Snapshot) {
	n := opmem.Changes()
	if f.memLoaded && f.memGen == n && f.memOp == s.Meta.Operator {
		return
	}
	f.memLoaded, f.memGen, f.memOp = true, n, s.Meta.Operator
	m := s.Meta
	if m.Operator == "" {
		f.showMemory(Operator{}, nil)
		return
	}
	v := f.v
	go func() {
		o, ok := v.hub.Settings().operator(m.Operator)
		var mine []opmem.Entry
		if ok {
			all, err := operatorStore(o.ID).Entries()
			if err != nil {
				log.Printf("operator %s memory: %v", o.Name, err)
			}
			for _, e := range all {
				if e.Session == m.ID {
					mine = append(mine, e)
				}
			}
			slices.SortFunc(mine, func(a, b opmem.Entry) int { return a.Updated.Compare(b.Updated) })
		}
		v.s.Update(func() {
			if v.focus == f {
				f.showMemory(o, mine)
			}
		})
	}()
}

const memRowH = 22.0

func (f *focusView) showMemory(o Operator, list []opmem.Entry) {
	f.memList = list
	f.mem.Clear()
	if len(list) == 0 {
		f.mem.H(0)
		return
	}
	v := f.v
	toggle := "Show"
	if f.memOpen {
		toggle = "Hide"
	}
	id := o.ID
	head := caution.HStack().Gap(8).Align("center").H(30).Kids(
		icon(icLayers, 12, "$inkFaint"),
		caution.Label("Memory written here").FontSize(12).Weight(600).Color("$inkDim"),
		caution.Label(fmt.Sprint(len(list))).FontSize(12).Mono().Color("$inkFaint"),
		caution.Panel().Fill(1),
		caution.Button("Open "+o.Name+"'s page").OnClick(func() { v.openOperator(id) }),
		caution.Button(toggle).OnClick(func() {
			f.memOpen = !f.memOpen
			f.showMemory(o, f.memList)
		}),
	)
	box := caution.VStack().Gap(0).Align("stretch").Anchor(caution.A{Left: px(24), Right: px(24), Top: px(0)}).Kids(head)
	h := 31.0
	if f.memOpen {
		for _, e := range list {
			box.Add(caution.HStack().Gap(10).Align("center").H(memRowH).Kids(
				caution.Label(clip(entryWhere(e), 28)).FontSize(11).Mono().Color("$inkFaint"),
				caution.Label(oneLine(e.Body)).FontSize(12).Color("$ink").Clips().Fill(1).Tip(e.Body),
			))
			h += memRowH
		}
		h = min(h+6, 31+6*memRowH+6)
	}
	f.mem.H(h).Kids(caution.Scroll().NoFade().Anchor(fill()).Kids(box))
}
