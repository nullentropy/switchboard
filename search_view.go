package main

import (
	"cmp"
	"fmt"
	"strings"
	"time"
	"unicode/utf8"

	caution "github.com/nullentropy/caution"
)

const (
	searchGroups = 100
	searchHeadH  = 46.0
	searchRowH   = 30.0
)

type searchScreen struct {
	screen   *caution.PanelNode
	field    *caution.TextFieldNode
	list     *caution.StackNode
	status   *caution.LabelNode
	query    string
	run      int
	indexing int
	from     *Agent
}

func (v *View) openSearch() {
	sc := &v.srch
	if sc.screen == nil {
		sc.field = caution.TextField("").Placeholder("Search every session's conversation").
			OnInput(func(q string) { sc.query = q; v.runSearch() })
		sc.field.OnDismiss(v.closeSearch)
		sc.status = caution.Label("").FontSize(12).Color("$inkFaint")
		sc.list = caution.VStack().Gap(10).Pad(wallPad).Align("stretch").
			Anchor(caution.A{Left: px(0), Right: px(0), Top: px(0)})
		sc.screen = caution.Panel().Bg("$bg").Anchor(fill()).Kids(caution.Dock().Anchor(fill()).Kids(
			caution.Panel().Dock("top").Height(56).Kids(
				caution.HStack().Gap(12).Align("center").Anchor(caution.A{Left: px(wallPad), Right: px(wallPad), CenterY: px(0)}).Kids(
					caution.Button("Back").Tip("Back to the wall (Esc)").OnClick(v.closeSearch),
					icon(icSearch, 16, "$inkDim"),
					sc.field.Grow(1),
					sc.status,
				),
				caution.Panel().Height(1).Bg("$edgeSoft").Anchor(caution.A{Left: px(0), Right: px(0), Bottom: px(0)}),
			),
			caution.Panel().Kids(
				caution.Glass().Anchor(fill()).OnPick(func(_, _ float64, _ caution.Node) {}),
				caution.Scroll().Anchor(fill()).Kids(sc.list),
			),
		))
	}
	v.closeFocus()
	v.closeDoneGoals()
	v.closeArchived()
	sc.from = nil
	if sc.screen.Parent() == nil {
		v.field.Add(sc.screen)
	}
	sc.field.Focus()
	v.indexSessions()
	v.runSearch()
}

func (v *View) closeSearch() {
	if v.srch.screen != nil {
		v.srch.screen.Remove()
	}
}

func (v *View) searchOpen() bool { return v.srch.screen != nil && v.srch.screen.Parent() != nil }

func (v *View) indexSessions() {
	sc := &v.srch
	if sc.indexing != 0 {
		return
	}
	sc.indexing = -1
	h := v.hub
	go func() {
		sessionSearch.refreshAll(h.Agents())
		todo := sessionSearch.unbuilt(h.Archived())
		if len(todo) > 0 {
			v.s.Update(func() {
				sc.indexing = len(todo)
				v.searchStatus(nil)
			})
			sessionSearch.buildAll(h, todo)
		}
		sessionSearch.prune(h)
		v.s.Update(func() {
			sc.indexing = 0
			if v.searchOpen() && len(todo) > 0 {
				v.runSearch()
			}
		})
	}()
}

func (v *View) runSearch() {
	sc := &v.srch
	sc.run++
	run, q := sc.run, sc.query
	needle := searchNeedle(q)
	if utf8.RuneCountInString(needle) < findMinRunes {
		v.drawSearch(q, nil)
		return
	}
	h := v.hub
	go func() {
		found := searchSessions(h, needle)
		v.s.Update(func() {
			if run == sc.run && v.searchOpen() {
				v.drawSearch(q, found)
			}
		})
	}()
}

func searchSessions(h *Hub, needle string) []sessionHits {
	live := h.Agents()
	sessionSearch.refreshAll(live)
	found := sessionSearch.scan(append(live, h.Archived()...), needle)
	newestHits(found, func(a *Agent) time.Time {
		s := a.Status()
		return cmp.Or(s.LastAt, s.Meta.Archived, s.Meta.Created)
	})
	return found
}

func (v *View) searchStatus(found []sessionHits) {
	sc := &v.srch
	switch {
	case sc.indexing > 0:
		sc.status.SetText(fmt.Sprintf("Indexing %s…", plural(sc.indexing, "session")))
	case len(found) == 0:
		sc.status.SetText("")
	default:
		n := 0
		for _, s := range found {
			n += s.total
		}
		sc.status.SetText(matchCount(n) + " in " + plural(len(found), "session"))
	}
}

func matchCount(n int) string {
	if n == 1 {
		return "1 match"
	}
	return fmt.Sprintf("%d matches", n)
}

func (v *View) drawSearch(q string, found []sessionHits) {
	v.searchStatus(found)
	var kids []caution.Node
	switch {
	case utf8.RuneCountInString(searchNeedle(q)) < findMinRunes:
		kids = append(kids, caution.VStack().Gap(6).Align("center").Pad(60).Kids(
			icon(icSearch, 32, "$inkFaint"),
			caution.Label("Search all sessions").FontSize(17).Weight(650),
			caution.Label("Finds text in every conversation on the wall and in the archive.").FontSize(13).Color("$inkDim"),
		))
	case len(found) == 0:
		kids = append(kids, caution.VStack().Gap(6).Align("center").Pad(60).Kids(
			icon(icSearch, 32, "$inkFaint"),
			caution.Label("No sessions match").FontSize(17).Weight(650),
			caution.Label(clip(strings.TrimSpace(q), 80)).FontSize(13).Color("$inkDim"),
		))
	}
	now := time.Now()
	for i, s := range found {
		if i == searchGroups {
			break
		}
		kids = append(kids, v.searchGroup(strings.TrimSpace(q), s, now))
	}
	setKids(v.srch.list, kids)
}

func (v *View) searchGroup(q string, s sessionHits, now time.Time) caution.Node {
	st := s.a.Status()
	m := st.Meta
	archived := v.hub.isArchived(s.a)
	glyph, when := stateIcon(st.State), agoLabel(s.last, now)
	if archived {
		glyph, when = icArchive, "Archived "+agoLabel(m.Archived, now)
	}
	newest := s.hits[len(s.hits)-1]
	head := caution.Panel().Height(searchHeadH).Kids(
		caution.Glass().HoverFill("$hover").Anchor(fill()).Tip(m.Title+"  ·  Open at the newest match").
			OnPick(func(_, _ float64, _ caution.Node) { v.openSearchHit(s.a, q, newest) }),
		caution.HStack().Gap(10).Align("center").Anchor(caution.A{Left: px(16), Right: px(16), CenterY: px(0)}).Kids(
			icon(glyph, 15, "$inkFaint"),
			caution.Label(clip(m.Title, 60)).FontSize(14).Weight(620),
			caution.Label(archWhere(st)).FontSize(12).Color("$inkDim").Grow(1).Clips(),
			caution.Label(matchCount(s.total)).FontSize(12).Color("$inkDim"),
			caution.Label(when).FontSize(12).Color("$inkFaint"),
		),
	)
	rows := []caution.Node{head}
	for _, h := range s.hits {
		rows = append(rows, v.searchRow(s.a, m, q, h, now))
	}
	return caution.Panel().Height(searchHeadH+searchRowH*float64(len(s.hits))+8).Bg("$panel").Radius(10).Border("$edgeSoft", 1).Clips().Kids(
		caution.VStack().Gap(0).Align("stretch").Anchor(caution.A{Left: px(0), Right: px(0), Top: px(0)}).Kids(rows...),
	)
}

func (v *View) searchRow(a *Agent, m Meta, q string, h searchHit, now time.Time) caution.Node {
	spans := markSpans([]caution.Span{{Text: h.snip}}, h.marks, -1)
	return caution.Panel().Height(searchRowH).Kids(
		caution.Glass().HoverFill("$hover").Anchor(fill()).Tip("Open "+m.Title+" at this match").
			OnPick(func(_, _ float64, _ caution.Node) { v.openSearchHit(a, q, h) }),
		caution.HStack().Gap(12).Align("center").Anchor(caution.A{Left: px(41), Right: px(16), CenterY: px(0)}).Kids(
			caution.Label(hitSpeaker(m, h)).FontSize(12).Color("$inkFaint").Width(72).Clips(),
			caution.RichText(spans...).FontSize(13).Color("$inkDim").SingleLine().ClickThrough().Grow(1).Clips(),
			caution.Label(agoLabel(h.at, now)).FontSize(12).Color("$inkFaint"),
		),
	)
}

func hitSpeaker(m Meta, h searchHit) string {
	switch h.kind {
	case EntryUser:
		switch from := h.tool; {
		case from == "switchboard":
			return "Switchboard"
		case from == "dispatcher":
			return "Dispatcher"
		case from == "parent":
			return "Parent"
		case strings.HasPrefix(from, "script:"):
			return "Script"
		case strings.HasPrefix(from, sessionOrigin):
			return "Session"
		}
		return "You"
	case EntryAssistant:
		return providerName(m.Provider)
	case EntryTool:
		return clip(h.tool, 12)
	case EntryError:
		return "Error"
	}
	return ""
}

func (v *View) openSearchHit(a *Agent, q string, h searchHit) {
	v.closeSearch()
	open := func() {
		v.showFocus(a)
		if v.focus != nil && v.focus.a == a {
			v.srch.from = a
			v.focus.find.jump(q, h.entry, h.n)
		}
	}
	if !v.hub.isArchived(a) {
		if v.tiles[a] != nil {
			v.selectSession(a)
		}
		open()
		return
	}
	go func() {
		v.hub.readArchived(a)
		v.s.Update(func() {
			if v.hub.isArchived(a) {
				open()
			}
		})
	}()
}
