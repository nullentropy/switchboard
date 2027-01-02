package main

import (
	"fmt"
	"math"
	"slices"
	"strconv"
	"strings"
	"time"

	caution "github.com/nullentropy/caution"

	"switchboard/widget"
)

const widgetRedraw = 250 * time.Millisecond

func toneColor(t, fallback string) string {
	switch t {
	case "good":
		return "$stReady"
	case "warn":
		return "$stNeed"
	case "bad":
		return "$stFail"
	}
	return fallback
}

func wtext(s string, size float64, color string, mono bool) *caution.RichTextNode {
	return caution.RichText(caution.Span{Text: s, Mono: mono}).FontSize(size).Color(color).Selectable()
}

func (f *focusView) addWidget(e Entry, idx int) shown {
	gutter := caution.Label(f.name()).FontSize(12).Weight(600).Width(72).Color("$ink")
	slot := caution.VStack().Grow(1).Align("stretch")
	f.list.Add(caution.HStack().Gap(12).Kids(gutter, slot))
	sh := shown{rev: e.Rev, gutter: gutter, body: slot, idx: idx, wid: e.Widget.ID}
	f.drawWidget(&sh, e)
	return sh
}

func (f *focusView) refreshWidget(sh *shown, e Entry) {
	wait := time.Until(sh.drawn.Add(widgetRedraw))
	if wait <= 0 {
		f.drawWidget(sh, e)
		return
	}
	if sh.due {
		return
	}
	sh.due = true
	idx, wid := sh.idx, sh.wid
	time.AfterFunc(wait, func() {
		f.v.s.Update(func() {
			if idx >= len(f.shown) || f.shown[idx].wid != wid || !f.shown[idx].due {
				return
			}
			es := f.a.Snapshot().Entries
			if idx < len(es) && es[idx].Kind == EntryWidget {
				f.drawWidget(&f.shown[idx], es[idx])
			}
		})
	})
}

func (f *focusView) drawWidget(sh *shown, e Entry) {
	sh.due = false
	sh.drawn = time.Now()
	sh.rev = e.Rev
	sh.wid = e.Widget.ID
	sh.body.Clear()
	a := f.a
	answer := func(ans widget.Answer) { go a.AnswerWidget(e.Widget.ID, ans) }
	if f.host != nil {
		answer = func(widget.Answer) {}
	}
	sh.body.Add(f.widgetCard(e, answer))
	if f.host == nil && !f.archived && slices.Contains(a.meta().PinsDropped, e.Widget.ID) {
		sh.body.Add(caution.HStack().Kids(caution.Button("Pin again").Tip("Keep this widget above the message box").OnClick(func() {
			go a.RestorePin(e.Widget.ID)
		})))
	}
}

func (f *focusView) widgetCard(e Entry, answer func(widget.Answer)) *caution.StackNode {
	w := e.Widget
	card := caution.VStack().Gap(10).Pad(14).Align("stretch")
	if w.Title != "" {
		card.Add(caution.RichText(caution.Span{Text: w.Title}).FontSize(13).Color(toneColor(w.Tone, "$ink")).Selectable())
	}
	switch w.Kind {
	case "table":
		card.Add(tableWidget(w.Table))
	case "progress":
		card.Add(progressWidget(w.Progress))
	case "keyvalue":
		card.Add(keyValueWidget(w.KeyValue))
	case "chart":
		card.Add(chartWidget(w.Chart))
	case "buttons":
		card.Add(buttonsWidget(w.Buttons, e.Answer, answer))
	case "form":
		card.Add(formWidget(w.Form, e.Answer, answer))
	case "shader":
		card.Add(shaderWidget(w.Shader))
	case "image":
		card.Add(f.imageWidget(w))
	}
	return card
}

func shaderWidget(s *widget.Shader) *caution.ShaderNode {
	return caution.Shader(caution.FX{Frag: s.Frag, Animate: s.Animate, Uniforms: s.Uniforms}).Height(s.Height).Clips()
}

func tableWidget(t *widget.Table) caution.Node {
	cols := make([]caution.GridCol, len(t.Columns))
	for i, c := range t.Columns {
		cols[i] = caution.GridCol{Grow: 1, Align: map[bool]caution.Align{true: caution.AlignEnd, false: caution.AlignStart}[c.Align == "right"]}
	}
	g := caution.Grid(cols).ColGap(16).RowGap(6)
	for _, c := range t.Columns {
		g.Add(wtext(c.Title, 12, "$inkFaint", false))
	}
	for _, r := range t.Rows {
		for j, cell := range r.Cells {
			g.Add(wtext(cell, 13, toneColor(r.Tone, "$ink"), t.Columns[j].Mono))
		}
	}
	if len(t.Rows) == 0 {
		return caution.VStack().Gap(6).Align("stretch").Kids(g, wtext("No rows", 12, "$inkFaint", false))
	}
	if len(t.Rows) <= 15 {
		return g
	}
	return caution.Scroll().Height(400).Kids(
		caution.VStack().Align("stretch").Anchor(caution.A{Left: px(0), Right: px(12), Top: px(0)}).Kids(g))
}

func meter(frac float64, color string, h float64) *caution.StackNode {
	frac = math.Max(0, math.Min(1, frac))
	return caution.HStack().Height(h).Clips().Kids(
		caution.Panel().Grow(math.Max(frac, 1e-4)).Height(h).Bg(color),
		caution.Panel().Grow(math.Max(1-frac, 1e-4)).Height(h))
}

func progressWidget(p *widget.Progress) *caution.StackNode {
	col := caution.VStack().Gap(10).Align("stretch")
	for _, b := range p.Bars {
		col.Add(caution.VStack().Gap(4).Align("stretch").Kids(
			caution.HStack().Gap(8).Kids(
				wtext(b.Label, 13, "$ink", false).Grow(1),
				wtext(strconv.Itoa(int(math.Round(b.Value*100)))+"%", 12, "$inkDim", true)),
			meter(b.Value, toneColor(b.Tone, "$accent"), 6)))
	}
	return col
}

func keyValueWidget(k *widget.KeyValue) *caution.GridNode {
	g := caution.Grid([]caution.GridCol{{}, {Grow: 1}}).ColGap(16).RowGap(6)
	for _, it := range k.Items {
		g.Add(wtext(it.Key, 13, "$inkDim", false))
		g.Add(wtext(it.Value, 13, toneColor(it.Tone, "$ink"), false))
	}
	return g
}

func seriesColor(s widget.Series, i int) string {
	return toneColor(s.Tone, []string{"$accent", "$phRead"}[i%2])
}

func fmtNum(v float64, unit string) string {
	s := strconv.FormatFloat(v, 'f', -1, 64)
	if a := math.Abs(v); a >= 1000 || (a > 0 && a < 0.01) || len(s) > 9 {
		s = strconv.FormatFloat(v, 'g', 4, 64)
	}
	return s + unit
}

func chartWidget(c *widget.Chart) *caution.StackNode {
	col := caution.VStack().Gap(10).Align("stretch")
	if len(c.Series) > 1 || c.Series[0].Name != "" {
		legend := caution.HStack().Gap(14).Align("center")
		for i, s := range c.Series {
			legend.Add(caution.HStack().Gap(6).Align("center").Kids(
				caution.Panel().Width(10).Height(10).Radius(2).Bg(seriesColor(s, i)),
				wtext(s.Name, 12, "$inkDim", false)))
		}
		col.Add(legend)
	}
	lo, hi := 0.0, 0.0
	for _, s := range c.Series {
		for _, v := range s.Values {
			lo, hi = math.Min(lo, v), math.Max(hi, v)
		}
	}
	span := hi - lo
	if span == 0 {
		span = 1
	}
	if c.Type == "bar" {
		g := caution.Grid([]caution.GridCol{{}, {Grow: 1}, {Align: "end"}}).ColGap(10).RowGap(6)
		for i := range c.Series[0].Values {
			label := ""
			if i < len(c.Labels) {
				label = c.Labels[i]
			}
			bars := caution.VStack().Gap(2).Align("stretch")
			var vals []string
			for si, s := range c.Series {
				bars.Add(meter((s.Values[i]-lo)/span, seriesColor(s, si), 10))
				vals = append(vals, fmtNum(s.Values[i], c.Unit))
			}
			g.Add(wtext(label, 12, "$inkDim", false))
			g.Add(bars)
			g.Add(wtext(strings.Join(vals, " / "), 12, "$inkDim", true))
		}
		col.Add(g)
		return col
	}
	const plotH = 120.0
	plot := caution.HStack().Gap(1).Height(plotH).Align("stretch")
	for i := range c.Series[0].Values {
		cell := caution.Panel().Grow(1).Height(plotH)
		for si, s := range c.Series {
			y := (s.Values[i] - lo) / span * (plotH - 4)
			cell.Add(caution.Panel().Height(4).Radius(2).Bg(seriesColor(s, si)).
				Anchor(caution.A{Left: px(0), Right: px(0), Bottom: px(y)}))
		}
		if i < len(c.Labels) {
			var vals []string
			for _, s := range c.Series {
				vals = append(vals, fmtNum(s.Values[i], c.Unit))
			}
			cell.Tip(c.Labels[i] + ": " + strings.Join(vals, " / "))
		}
		plot.Add(cell)
	}
	axis := caution.VStack().Width(64).Height(plotH).Kids(
		wtext(fmtNum(hi, c.Unit), 11, "$inkFaint", true), caution.Panel().Grow(1), wtext(fmtNum(lo, c.Unit), 11, "$inkFaint", true))
	col.Add(caution.HStack().Gap(8).Align("stretch").Kids(axis,
		caution.Panel().Grow(1).Height(plotH).Bg("$panelInset").Radius(4).Clips().Kids(plot.Anchor(fill()))))
	if n := len(c.Labels); n > 0 {
		col.Add(caution.HStack().Kids(caution.Panel().Width(72),
			wtext(c.Labels[0], 11, "$inkFaint", false), caution.Panel().Grow(1), wtext(c.Labels[n-1], 11, "$inkFaint", false)))
	}
	return col
}

func buttonsWidget(b *widget.Buttons, ans *widget.Answer, answer func(widget.Answer)) caution.Node {
	col := caution.VStack().Gap(10).Align("stretch")
	if b.Prompt != "" {
		col.Add(wtext(b.Prompt, 13, "$ink", false))
	}
	if ans != nil {
		col.Add(wtext("You chose “"+ans.Clicked+"”", 13, "$inkDim", false))
		return col
	}
	row := caution.HStack().Gap(8).Align("center")
	sent := false
	for _, x := range b.Buttons {
		label := x.Label
		btn := caution.Button(label).OnClick(func() {
			if !sent {
				sent = true
				answer(widget.Answer{Clicked: label})
			}
		})
		if c := toneColor(x.Tone, ""); c != "" {
			btn.Color(c)
		}
		row.Add(btn)
	}
	return col.Add(row)
}

func formWidget(fm *widget.Form, ans *widget.Answer, answer func(widget.Answer)) *caution.StackNode {
	g := caution.Grid([]caution.GridCol{{}, {Grow: 1}}).ColGap(14).RowGap(8)
	if ans != nil {
		for _, x := range fm.Fields {
			g.Add(wtext(x.Label, 13, "$inkDim", false))
			v := ans.Values[x.Name]
			if v == "" {
				g.Add(wtext("(empty)", 13, "$inkFaint", false))
			} else {
				g.Add(wtext(v, 13, "$ink", false))
			}
		}
		return caution.VStack().Gap(8).Align("stretch").Kids(g, wtext("Submitted", 12, "$inkFaint", false))
	}
	vals := map[string]string{}
	errL := caution.Label("").FontSize(12).Color("$stFail")
	sent := false
	submit := func() {
		if sent {
			return
		}
		for _, x := range fm.Fields {
			if x.Required && strings.TrimSpace(vals[x.Name]) == "" {
				errL.SetText(fmt.Sprintf("Fill in %s.", x.Label))
				return
			}
		}
		sent = true
		out := map[string]string{}
		for _, x := range fm.Fields {
			out[x.Name] = vals[x.Name]
		}
		answer(widget.Answer{Values: out})
	}
	for _, x := range fm.Fields {
		name := x.Name
		vals[name] = x.Default
		label := x.Label
		if x.Required {
			label += " *"
		}
		g.Add(wtext(label, 13, "$inkDim", false))
		switch x.Kind {
		case "text":
			fld := caution.TextField(x.Default).Placeholder(x.Placeholder)
			fld.OnInput(func(s string) { vals[name] = s })
			fld.OnSubmit(func(s string) { vals[name] = s; submit() })
			g.Add(fld)
		case "textarea":
			fld := caution.TextArea(x.Default).Placeholder(x.Placeholder).Rows(x.Rows)
			fld.OnInput(func(s string) { vals[name] = s })
			g.Add(fld)
		case "choice":
			sel := 0
			for i, o := range x.Options {
				if o == x.Default {
					sel = i
				}
			}
			opts := x.Options
			vals[name] = opts[sel]
			pick := func(i int) {
				if i >= 0 && i < len(opts) {
					vals[name] = opts[i]
				}
			}
			if len(opts) <= 4 {
				g.Add(caution.Radio(opts, sel).OnSelect(pick))
			} else {
				g.Add(caution.Select(opts, sel).OnSelect(pick))
			}
		}
	}
	label := fm.SubmitLabel
	if label == "" {
		label = "Submit"
	}
	return caution.VStack().Gap(10).Align("stretch").Kids(g,
		caution.HStack().Gap(10).Align("center").Kids(caution.Button(label).OnClick(submit), errL))
}

type pinStrip struct {
	node  *caution.PanelNode
	key   string
	drawn time.Time
	due   bool
}

func (f *focusView) syncPins(pins []Entry) {
	var b strings.Builder
	for _, e := range pins {
		fmt.Fprintf(&b, "%s:%d ", e.Widget.ID, e.Rev)
	}
	key := b.String()
	if key == f.pins.key {
		return
	}
	if wait := time.Until(f.pins.drawn.Add(widgetRedraw)); wait > 0 {
		if !f.pins.due {
			f.pins.due = true
			time.AfterFunc(wait, func() {
				f.v.s.Update(func() {
					f.pins.due = false
					if f.v.focus == f {
						f.syncPins(f.a.Status().Pins)
					}
				})
			})
		}
		return
	}
	f.pins.key, f.pins.drawn = key, time.Now()
	f.pins.node.Clear()
	if len(pins) == 0 {
		return
	}
	col := caution.VStack().Gap(8).Pad(12).Align("stretch")
	for _, e := range pins {
		col.Add(f.pinCard(e))
	}
	var body caution.Node = col
	if len(pins) > 3 {
		body = caution.Scroll().NoFade().Height(360).Kids(col.Anchor(caution.A{Left: px(0), Right: px(12), Top: px(0)}))
	}
	f.pins.node.Kids(caution.VStack().Align("stretch").Anchor(caution.A{Left: px(0), Right: px(0), Top: px(0)}).Kids(caution.Panel().Height(1).Bg("$edgeSoft"), body))
}

func (f *focusView) pinCard(e Entry) caution.Node {
	a, id := f.a, e.Widget.ID
	answer := func(ans widget.Answer) { go a.AnswerWidget(id, ans) }
	if f.host != nil {
		answer = func(widget.Answer) {}
	}
	drop := caution.Panel().Width(24).Height(24).Radius(6).Kids(
		icon(icClose, 13, "$inkFaint").Anchor(caution.A{CenterX: px(0), CenterY: px(0)}),
		caution.Glass().HoverFill("$hover").Anchor(fill()).Tip("Dismiss").OnPick(func(_, _ float64, _ caution.Node) { go a.DropPin(id) }))
	return caution.HStack().Align("start").Kids(f.widgetCard(e, answer).Grow(1), caution.VStack().Pad(8).Kids(drop))
}

type pinBar struct {
	node *caution.PanelNode
	frac float64
}

func newPinBar() *pinBar {
	return &pinBar{node: caution.Panel().Height(3).NoFade().Anchor(caution.A{Left: px(0), Right: px(0), Bottom: px(0)}), frac: -1}
}

func (b *pinBar) set(pins []Entry) {
	frac, ok := pinProgress(pins)
	if !ok {
		frac = -1
	}
	if frac == b.frac {
		return
	}
	b.frac = frac
	b.node.Clear()
	if ok {
		b.node.Kids(caution.Panel().Bg("$edgeSoft").Anchor(fill()), meter(frac, "$accent", 3).Anchor(fill()))
	}
}
