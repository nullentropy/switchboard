package main

import (
	"cmp"
	"fmt"
	"sort"
	"strings"
	"unicode"
	"unicode/utf8"

	caution "github.com/nullentropy/caution"

	"switchboard/platform"
)

const icClose = "\ue1b2"

const (
	findMinRunes = 2
	findNear     = 30
	findInline   = 256
)

type findHit struct{ entry, n int }

type findText struct {
	low    string
	title  int
	hits   int
	ranges [][2]int
}

type findPaint struct {
	epoch, cur int
	output     bool
}

type findBar struct {
	f                *focusView
	box              *caution.PanelNode
	field            *caution.TextFieldNode
	count            *caution.LabelNode
	on               bool
	q, needle        string
	cleared, revised int
	texts            []findText
	revs             []int
	indexed          bool
	indexing         bool
	run, epoch       int
	matched          []int
	hits             []findHit
	total            int
	cur              int
	want             findHit
	painted          map[int]findPaint
}

func newFindBar(f *focusView) *findBar {
	b := &findBar{f: f, cur: -1, want: findHit{-1, -1}, painted: map[int]findPaint{}}
	b.field = caution.TextField("").Placeholder("Find in this session").NavKeys(true).Debounce(0)
	b.field.OnInput(b.search)
	b.field.OnSubmit(func(string) { b.submit() })
	b.field.OnNav(func(d int) { b.step(d) })
	b.field.OnDismiss(b.close)
	b.count = caution.Label("").FontSize(12).Color("$inkFaint")
	b.box = caution.Panel().Dock("top").Height(0).Bg("$panelAlt").Clips().Kids(
		caution.HStack().Gap(10).Align("center").Anchor(caution.A{Left: px(24), Right: px(24), CenterY: px(0)}).Kids(
			icon(icSearch, 14, "$inkFaint"),
			b.field.Grow(1),
			b.count,
			arrowButton("↑", "Previous match (Enter)", func() { b.step(-1) }),
			arrowButton("↓", "Next match ("+platform.ModLabel+"G)", func() { b.step(1) }),
			iconButton(icClose, "Close (Esc)", b.close),
		),
		caution.Panel().Height(1).Bg("$edgeSoft").Anchor(caution.A{Left: px(0), Right: px(0), Bottom: px(0)}),
	)
	return b
}

func (b *findBar) open() {
	if !b.on {
		b.on = true
		b.box.Height(44)
		b.sync()
	}
	b.field.Focus()
}

func (b *findBar) short() bool { return utf8.RuneCountInString(b.q) < findMinRunes }

func (b *findBar) close() {
	if !b.on {
		return
	}
	b.on = false
	b.want = findHit{-1, -1}
	b.box.Height(0)
	b.unpaint()
	b.forget()
	b.q, b.needle = "", ""
	b.field.SetValue("")
	b.count.SetText("")
	b.f.composer.Focus()
}

func (b *findBar) forget() {
	b.run++
	b.indexed, b.texts, b.revs, b.matched, b.hits, b.total, b.cur = false, nil, nil, nil, nil, 0, -1
	clear(b.painted)
}

func toolTitle(e Entry) string {
	return clip(cmp.Or(e.Text, e.Tool), 96)
}

func toolOutput(e Entry) []string {
	if e.Detail == "" || len(e.Diff) > 0 && !e.Failed {
		return nil
	}
	return strings.Split(trimLines(e.Detail, 14, 1600), "\n")
}

func entryText(e Entry) (string, int) {
	var sb strings.Builder
	if e.Kind != EntryTool {
		for _, sp := range entrySpans(e, nil) {
			sb.WriteString(sp.Text)
		}
		return sb.String(), -1
	}
	title := toolTitle(e)
	sb.WriteString(title)
	for _, ln := range toolOutput(e) {
		sb.WriteByte('\n')
		sb.WriteString(ln)
	}
	return sb.String(), utf8.RuneCountInString(title)
}

func indexEntry(e Entry) findText {
	text, title := entryText(e)
	return findText{low: strings.Map(unicode.ToLower, text), title: title}
}

func (d entryDelta) index() []findText {
	texts := make([]findText, 0, len(d.changed)+len(d.added))
	for _, c := range d.changed {
		texts = append(texts, indexEntry(c.e))
	}
	for _, e := range d.added {
		texts = append(texts, indexEntry(e))
	}
	return texts
}

func (b *findBar) sync() (ready, changed bool) {
	if b.indexing {
		return false, false
	}
	d := b.f.a.entriesSince(b.cleared, b.revised, b.revs)
	fresh := d.cleared != b.cleared || !b.indexed
	if fresh {
		b.forget()
	}
	if len(d.changed)+len(d.added) <= findInline {
		b.keep(d, d.index())
		return true, fresh || len(d.changed)+len(d.added) > 0
	}
	b.indexing = true
	run := b.run
	go func() {
		texts := d.index()
		b.f.v.s.Update(func() {
			b.indexing = false
			if !b.on {
				return
			}
			if b.run == run {
				b.keep(d, texts)
			}
			if ready, _ := b.sync(); ready {
				b.aim()
				b.show()
			}
		})
	}()
	return false, false
}

func (b *findBar) keep(d entryDelta, texts []findText) {
	b.indexed, b.cleared, b.revised = true, d.cleared, d.revised
	reorder := d.total < len(b.texts)
	for i := d.total; i < len(b.texts); i++ {
		b.total -= b.texts[i].hits
	}
	b.texts, b.revs = b.texts[:min(len(b.texts), d.total)], b.revs[:min(len(b.revs), d.total)]
	for k, c := range d.changed {
		texts[k].hits, texts[k].ranges = b.texts[c.i].hits, b.texts[c.i].ranges
		b.texts[c.i], b.revs[c.i] = texts[k], c.e.Rev
		if b.match(c.i) {
			reorder = true
			b.epoch++
		}
	}
	for k, e := range d.added {
		i := len(b.texts)
		b.texts, b.revs = append(b.texts, texts[len(d.changed)+k]), append(b.revs, e.Rev)
		if !b.match(i) {
			continue
		}
		b.matched = append(b.matched, i)
		for n := range b.texts[i].ranges {
			b.hits = append(b.hits, findHit{i, n})
		}
	}
	if reorder {
		b.order()
	}
	if b.cur < 0 || b.cur >= len(b.hits) {
		b.cur = len(b.hits) - 1
	}
}

func (b *findBar) match(i int) bool {
	t := &b.texts[i]
	had := len(t.ranges) > 0
	b.total -= t.hits
	t.hits, t.ranges = 0, t.ranges[:0]
	switch {
	case b.needle == "":
	case b.short():
		t.hits = strings.Count(t.low, b.needle)
	default:
		t.ranges = findIn(t.ranges, t.low, b.needle)
		t.hits = len(t.ranges)
	}
	b.total += t.hits
	return had || len(t.ranges) > 0
}

func (b *findBar) order() {
	held := findHit{-1, -1}
	if b.cur >= 0 && b.cur < len(b.hits) {
		held = b.hits[b.cur]
	}
	b.hits, b.matched, b.cur = b.hits[:0], b.matched[:0], -1
	for i := range b.texts {
		rs := b.texts[i].ranges
		if len(rs) == 0 {
			continue
		}
		b.matched = append(b.matched, i)
		for n := range rs {
			if (findHit{i, n}) == held {
				b.cur = len(b.hits)
			}
			b.hits = append(b.hits, findHit{i, n})
		}
	}
}

func (b *findBar) search(q string) {
	was := b.needle
	narrower := utf8.RuneCountInString(was) >= findMinRunes
	b.q = strings.TrimSpace(q)
	b.needle = strings.Map(unicode.ToLower, b.q)
	if b.needle != was && b.indexed {
		b.epoch++
		if narrower && strings.HasPrefix(b.needle, was) {
			for _, i := range b.matched {
				b.match(i)
			}
		} else {
			for i := range b.texts {
				b.match(i)
			}
		}
		b.cur = -1
		b.order()
	}
	if ready, _ := b.sync(); ready {
		b.cur = len(b.hits) - 1
		b.aim()
		b.show()
	}
}

func (b *findBar) jump(q string, entry, n int) {
	b.open()
	b.want = findHit{entry, n}
	b.field.SetValue(q)
	b.search(q)
}

func (b *findBar) aim() {
	if b.want.entry < 0 {
		return
	}
	want := b.want
	b.want = findHit{-1, -1}
	if len(b.hits) == 0 {
		return
	}
	b.cur = 0
	for i, h := range b.hits {
		if h.entry > want.entry || h.entry == want.entry && h.n > want.n {
			break
		}
		b.cur = i
	}
}

func (b *findBar) show() {
	if b.short() || b.cur < 0 || b.cur >= len(b.hits) {
		b.paint()
		return
	}
	b.reveal()
}

func (b *findBar) refresh() {
	if !b.on {
		return
	}
	if ready, changed := b.sync(); ready && changed {
		b.paint()
	}
}

func (b *findBar) submit() { b.step(-1) }

func (b *findBar) step(d int) {
	if len(b.hits) == 0 || b.short() {
		return
	}
	b.cur = (b.cur + d + len(b.hits)) % len(b.hits)
	b.reveal()
}

func (b *findBar) reveal() {
	f := b.f
	h := b.hits[b.cur]
	f.showEntry(h.entry)
	if h.entry >= len(f.shown) || f.shown[h.entry].text == nil {
		b.paint()
		return
	}
	sh := &f.shown[h.entry]
	at := sh.text
	if t := b.texts[h.entry]; t.title >= 0 {
		if sh.run != nil {
			f.unfold(sh.run)
		}
		if t.ranges[h.n][0] > t.title {
			if e, ok := f.a.entry(h.entry); ok && !sh.open {
				f.showDetail(sh, e)
			}
			if sh.out != nil {
				at = sh.out
			}
		}
	}
	b.paint()
	at.Reveal()
}

func (b *findBar) unpaint() {
	for i := range b.painted {
		b.restore(i)
	}
	clear(b.painted)
}

func (b *findBar) paint() {
	switch {
	case b.q == "":
		b.count.SetText("")
	case b.total == 0:
		b.count.SetText("No matches")
	case b.short() && b.total == 1:
		b.count.SetText("1 match")
	case b.short():
		b.count.SetText(fmt.Sprintf("%d matches", b.total))
	default:
		b.count.SetText(fmt.Sprintf("%d of %d", b.cur+1, len(b.hits)))
	}
	current := findHit{-1, -1}
	lo, hi := 0, -1
	if b.cur >= 0 && b.cur < len(b.hits) && !b.short() {
		current = b.hits[b.cur]
		lo, hi = max(current.entry-findNear, 0), min(current.entry+findNear, len(b.f.shown)-1, len(b.texts)-1)
	}
	for i := range b.painted {
		if i < lo || i > hi || len(b.texts[i].ranges) == 0 {
			b.restore(i)
			delete(b.painted, i)
		}
	}
	for i := lo; i <= hi; i++ {
		t, sh := b.texts[i], &b.f.shown[i]
		if len(t.ranges) == 0 || sh.text == nil {
			continue
		}
		cur := -1
		if current.entry == i {
			cur = current.n
		}
		key := findPaint{b.epoch, cur, sh.out != nil}
		if was, ok := b.painted[i]; ok && was == key {
			continue
		}
		b.painted[i] = key
		if t.title < 0 {
			sh.text.SetSpans(markSpans(sh.spans, t.ranges, cur)...)
			continue
		}
		k := sort.Search(len(t.ranges), func(j int) bool { return t.ranges[j][0] > t.title })
		sh.text.SetSpans(markSpans(sh.spans, t.ranges[:k], cur)...)
		if sh.out == nil {
			continue
		}
		rest := make([][2]int, len(t.ranges)-k)
		for j, r := range t.ranges[k:] {
			rest[j] = [2]int{r[0] - t.title - 1, r[1] - t.title - 1}
		}
		sh.out.SetSpans(markSpans(sh.outSpans, rest, cur-k)...)
	}
}

func (b *findBar) restore(i int) {
	if i >= len(b.f.shown) || b.f.shown[i].text == nil {
		return
	}
	sh := &b.f.shown[i]
	sh.text.SetSpans(sh.spans...)
	if sh.out != nil {
		sh.out.SetSpans(sh.outSpans...)
	}
}

func entrySpans(e Entry, l *fileLinker) []caution.Span {
	switch e.Kind {
	case EntryUser:
		text := e.Text
		if e.From == "switchboard" {
			text = strings.TrimSpace(strings.TrimPrefix(text, "[switchboard]"))
		}
		if text == "" {
			return nil
		}
		return []caution.Span{{Text: text}}
	case EntryAssistant:
		return l.markdown(e.Text)
	case EntryError:
		return []caution.Span{{Text: e.Text, Mono: true}}
	}
	return nil
}

func lowerText(spans []caution.Span) string {
	var sb strings.Builder
	for _, sp := range spans {
		sb.WriteString(strings.Map(unicode.ToLower, sp.Text))
	}
	return sb.String()
}

func findIn(out [][2]int, low, needle string) [][2]int {
	if needle == "" {
		return out
	}
	n := utf8.RuneCountInString(needle)
	at, runes := 0, 0
	for {
		k := strings.Index(low[at:], needle)
		if k < 0 {
			return out
		}
		runes += utf8.RuneCountInString(low[at : at+k])
		out = append(out, [2]int{runes, runes + n})
		runes += n
		at += k + len(needle)
	}
}

func markSpans(spans []caution.Span, ranges [][2]int, cur int) []caution.Span {
	var out []caution.Span
	at, ri := 0, 0
	for _, sp := range spans {
		r := []rune(sp.Text)
		lo, hi := at, at+len(r)
		for p := lo; p < hi; {
			for ri < len(ranges) && ranges[ri][1] <= p {
				ri++
			}
			piece := sp
			end := hi
			switch {
			case ri < len(ranges) && ranges[ri][0] <= p:
				end = min(hi, ranges[ri][1])
				piece.Bg, piece.Color = "$needBg", "$ink"
				if ri == cur {
					piece.Bg, piece.Color = "$stNeed", "$bg"
				}
			case ri < len(ranges):
				end = min(hi, ranges[ri][0])
			}
			piece.Text = string(r[p-lo : end-lo])
			out = append(out, piece)
			p = end
		}
		at = hi
	}
	return out
}

func arrowButton(arrow, tip string, fn func()) *caution.PanelNode {
	return caution.Panel().Width(28).Height(28).Radius(7).Bg("$panelAlt").Border("$edgeSoft", 1).Kids(
		caution.Label(arrow).FontSize(14).Color("$inkDim").Anchor(caution.A{CenterX: px(0), CenterY: px(0)}),
		caution.Glass().Anchor(fill()).Tip(tip).OnPick(func(_, _ float64, _ caution.Node) { fn() }),
	)
}
