package main

import (
	"fmt"
	"path"
	"strings"

	caution "github.com/nullentropy/caution"

	"switchboard/driver"
)

type paneEntry struct {
	key  string
	node caution.Node
}

type reviewPane struct {
	rv       *reviewView
	node     *caution.PanelNode
	state    *caution.LabelNode
	open     *caution.PanelNode
	feed     *caution.StackNode
	with     *caution.LabelNode
	composer *caution.TextAreaNode
	a        *Agent
	drawn    []paneEntry
	linked   bool
}

func newReviewPane(rv *reviewView) *reviewPane {
	p := &reviewPane{rv: rv}
	p.state = caution.Label("").FontSize(11).Color("$inkFaint")
	p.open = caution.Panel().Width(0).Height(18)
	head := caution.Panel().Dock("top").Height(40).Kids(
		caution.HStack().Gap(7).Align("center").Anchor(caution.A{Left: px(16), CenterY: px(0)}).Kids(
			icon(icSparkles, 12, "$inkDim"),
			caution.Label("Agent").FontSize(13).Weight(650),
			p.state,
		),
		p.open.Anchor(caution.A{Right: px(10), CenterY: px(0)}),
	)
	p.feed = caution.VStack().Gap(14).Pad(16).Align("stretch").Anchor(caution.A{Left: px(0), Right: px(0), Top: px(0)})
	p.with = caution.Label("").FontSize(11).Color("$inkFaint").Clips().Anchor(caution.A{Left: px(16), Right: px(16), Top: px(8)})
	p.composer = caution.TextArea("").Placeholder("Ask about this change").Rows(2).MaxRows(6).EnterSends().
		Anchor(caution.A{Left: px(12), Right: px(12), Top: px(26), Bottom: px(12)})
	p.composer.OnSubmit(p.send)
	compose := caution.Panel().Dock("bottom").Height(86).Bg("$panel").Kids(p.with, p.composer)
	p.composer.OnHeight(func(h float64) { compose.Height(h + 38) })
	p.node = caution.Panel().Bg("$bg").Kids(
		caution.Dock().Anchor(fill()).Kids(
			head,
			caution.Panel().Dock("top").Height(1).Bg("$edgeSoft"),
			compose,
			caution.Panel().Dock("bottom").Height(1).Bg("$edgeSoft"),
			caution.Scroll().StickBottom().NoFade().Kids(p.feed),
		))
	p.showSelection(nil)
	return p
}

func (p *reviewPane) focus() {
	p.rv.v.closeDialog()
	p.composer.Focus()
}

func (p *reviewPane) showSelection(sel *reviewSel) {
	if sel == nil {
		p.with.SetText("Lines you select go with your message")
		return
	}
	p.with.SetText(fmt.Sprintf("With %s of %s", plural(len(sel.lines), "selected line"), path.Base(sel.path)))
}

func entryKey(e Entry) string {
	return fmt.Sprintf("%d|%d|%d|%d|%t", e.Kind, e.Rev, len(e.Text), len(e.Detail), e.Failed)
}

func paneIntro() *caution.LabelNode {
	return caution.Label("Ask about this change. The agent reads the whole diff.").FontSize(13).Color("$inkFaint").Wrap()
}

func (p *reviewPane) update() {
	v := p.rv.v
	a := v.hub.reviewAgent(p.rv.ref)
	if a != p.a || len(p.drawn) == 0 {
		p.a, p.drawn = a, nil
		p.feed.Clear()
	}
	if a == nil {
		p.state.SetText("")
		p.open.Clear().Width(0)
		p.linked = false
		p.feed.Add(paneIntro())
		return
	}
	snap := a.Snapshot()
	var es []Entry
	for _, e := range snap.Entries {
		if e.Kind != EntryWidget {
			es = append(es, e)
		}
	}
	if len(es) == 0 {
		p.feed.Add(paneIntro())
	}
	k := 0
	for k < len(p.drawn) && k < len(es) && p.drawn[k].key == entryKey(es[k]) {
		k++
	}
	for _, d := range p.drawn[k:] {
		d.node.Remove()
	}
	p.drawn = p.drawn[:k]
	for _, e := range es[k:] {
		n := p.entryNode(e, snap.Meta.Provider)
		p.feed.Add(n)
		p.drawn = append(p.drawn, paneEntry{entryKey(e), n})
	}
	state := ""
	switch snap.State {
	case Working, Starting:
		state = "Working"
		if snap.Activity != "" {
			state = clip(snap.Activity, 36)
		}
	case NeedsYou:
		state = "Needs you"
	}
	p.state.SetText(state)
	if !p.linked {
		p.linked = true
		p.open.Clear().Width(textW("Open session", 11, false) + 14).Kids(
			linkChip("Open session", "Open the review's agent as a session", func() {
				v.closeReview()
				v.selectSession(a)
				v.openFocus(a)
			}).Anchor(fill()))
	}
}

func (p *reviewPane) entryNode(e Entry, provider string) caution.Node {
	open := p.rv.v.openLink
	switch e.Kind {
	case EntryUser:
		return caution.VStack().Gap(3).Align("stretch").Kids(
			caution.Label("You").FontSize(11).Weight(650).Color("$accent"),
			caution.RichText(caution.Span{Text: e.Text}).FontSize(13).Selectable())
	case EntryAssistant:
		return caution.VStack().Gap(3).Align("stretch").Kids(
			caution.Label(providerName(provider)).FontSize(11).Weight(650).Color("$inkDim"),
			linkText(markdownSpans(e.Text), open).FontSize(13).Selectable())
	case EntryTool:
		return caution.Label(clip(toolName(e.Tool)+" "+driver.OneLine(e.Text), 54)).FontSize(11).Mono().Color("$inkFaint").Clips()
	case EntryError:
		return caution.RichText(caution.Span{Text: e.Text}).FontSize(12).Color("$stFail").Selectable()
	case EntryNote:
		return caution.RichText(caution.Span{Text: e.Text, Italic: true}).FontSize(12).Color("$inkFaint")
	}
	return caution.Panel().Height(0)
}

func (p *reviewPane) send(text string) {
	if strings.TrimSpace(text) == "" {
		return
	}
	rv, v := p.rv, p.rv.v
	sel := rv.selection()
	p.composer.ClearValue()
	go func() {
		_, err := v.hub.AskReview(rv.ref, text, sel)
		v.s.Update(func() {
			if err != nil {
				p.composer.SetValue(text)
				v.toast("The agent did not get your question: " + err.Error() + ".")
				return
			}
			if v.review == rv {
				p.update()
			}
		})
	}()
}

func (v *View) reviewAgentChanged(a *Agent, snap Status) {
	rv := v.review
	if rv == nil {
		return
	}
	if r := snap.Meta.Review; r != nil && r.same(rv.ref) {
		rv.pane.update()
	}
}
