package main

import (
	"regexp"
	"strings"
	"unicode/utf8"

	caution "github.com/nullentropy/caution"
)

var ruleRE = regexp.MustCompile(`^\s*\|?\s*:?-+:?\s*(\|\s*:?-+:?\s*)*\|?\s*$`)

func leadingSpace(ln string) int {
	i := 0
	for i < len(ln) && (ln[i] == ' ' || ln[i] == '\t' || ln[i] == '\n' || ln[i] == '\f' || ln[i] == '\r') {
		i++
	}
	return i
}

func bulletLead(ln string) (indent string, rest string, ok bool) {
	i := leadingSpace(ln)
	if i+1 < len(ln) && (ln[i] == '-' || ln[i] == '*' || ln[i] == '+') && ln[i+1] == ' ' {
		return ln[:i], ln[i+2:], true
	}
	return "", ln, false
}

func orderedLead(ln string) bool {
	i := leadingSpace(ln)
	from := i
	for i < len(ln) && ln[i] >= '0' && ln[i] <= '9' {
		i++
	}
	return i > from && i+1 < len(ln) && (ln[i] == '.' || ln[i] == ')') && ln[i+1] == ' '
}

type inlineMark struct {
	from, to     int
	label, close int
}

func codeMark(s string, i int) (inlineMark, bool) {
	j := strings.IndexByte(s[i+1:], '`')
	if j < 1 {
		return inlineMark{}, false
	}
	return inlineMark{from: i, to: i + j + 2}, true
}

func boldMark(s string, i int) (inlineMark, bool) {
	if !strings.HasPrefix(s[i:], "**") {
		return inlineMark{}, false
	}
	j := strings.IndexByte(s[i+2:], '*')
	if j < 1 || !strings.HasPrefix(s[i+2+j:], "**") {
		return inlineMark{}, false
	}
	return inlineMark{from: i, to: i + j + 4}, true
}

func linkMark(s string, i int) (inlineMark, bool) {
	j := strings.IndexByte(s[i+1:], ']')
	if j < 1 {
		return inlineMark{}, false
	}
	label := i + 1 + j
	if label+1 >= len(s) || s[label+1] != '(' {
		return inlineMark{}, false
	}
	k := label + 2
	for k < len(s) && s[k] != ')' && s[k] != '\n' {
		if s[k] != '(' {
			k++
			continue
		}
		m := k + 1
		for m < len(s) && s[m] != '(' && s[m] != ')' && s[m] != '\n' {
			m++
		}
		if m >= len(s) || s[m] != ')' {
			break
		}
		k = m + 1
	}
	if k == label+2 || k >= len(s) || s[k] != ')' {
		return inlineMark{}, false
	}
	return inlineMark{from: i, to: k + 1, label: label, close: k}, true
}

func nextMark(s string, from int) (inlineMark, bool) {
	for i := from; i < len(s); i++ {
		var m inlineMark
		ok := false
		switch s[i] {
		case '`':
			m, ok = codeMark(s, i)
		case '*':
			m, ok = boldMark(s, i)
		case '[':
			m, ok = linkMark(s, i)
		}
		if ok {
			return m, true
		}
	}
	return inlineMark{}, false
}

func markdownSpans(md string) []caution.Span { return (*fileLinker)(nil).markdown(md) }

func (fl *fileLinker) markdown(md string) []caution.Span {
	lines := strings.Split(strings.TrimRight(md, "\n"), "\n")
	out := make([]caution.Span, 0, len(lines)+len(lines)/2)
	inFence, inCode, inList := false, false, false
	for i := 0; i < len(lines); i++ {
		ln := lines[i]
		nl := "\n"
		if i == len(lines)-1 {
			nl = ""
		}
		if !inFence {
			if inCode && !codeLine(lines, i) {
				inCode = false
			}
			if !inCode && !inList && indented(ln) && (i == 0 || blank(lines[i-1])) {
				inCode = true
			}
			if inCode {
				out = fl.appendLinks(out, caution.Span{Text: unindent(ln) + nl, Mono: true, Color: "$inkDim"})
				continue
			}
		}
		if strings.HasPrefix(strings.TrimSpace(ln), "```") {
			inFence = !inFence
			continue
		}
		if inFence {
			out = fl.appendLinks(out, caution.Span{Text: ln + nl, Mono: true, Color: "$inkDim"})
			continue
		}
		indent, rest, bullet := bulletLead(ln)
		if !blank(ln) && !indented(ln) {
			inList = bullet || orderedLead(ln)
		}
		if isTable(lines, i) {
			end := i + 2
			for end < len(lines) && strings.Contains(lines[end], "|") && !blank(lines[end]) {
				end++
			}
			out = append(out, fl.table(lines[i], lines[i+1], lines[i+2:end])...)
			if end < len(lines) {
				out = append(out, caution.Span{Text: "\n", Mono: true})
			}
			i = end - 1
			continue
		}
		if h := strings.TrimLeft(ln, "#"); len(h) < len(ln) && strings.HasPrefix(h, " ") {
			out = fl.appendLinks(out, caution.Span{Text: strings.TrimSpace(h) + nl, Bold: true})
			continue
		}
		if bullet {
			out = append(out, caution.Span{Text: indent + "• ", Color: "$inkFaint"})
			ln = rest
		}
		out = fl.appendInline(out, ln+nl)
	}
	if len(out) == 0 {
		return nil
	}
	return out
}

func blank(ln string) bool { return strings.TrimSpace(ln) == "" }

func indented(ln string) bool {
	return !blank(ln) && (strings.HasPrefix(ln, "\t") || strings.HasPrefix(ln, "    "))
}

func unindent(ln string) string {
	if strings.HasPrefix(ln, "\t") {
		return ln[1:]
	}
	return strings.TrimPrefix(ln, "    ")
}

func codeLine(lines []string, i int) bool {
	if indented(lines[i]) {
		return true
	}
	if !blank(lines[i]) {
		return false
	}
	for _, ln := range lines[i+1:] {
		if !blank(ln) {
			return indented(ln)
		}
	}
	return false
}

func isTable(lines []string, i int) bool {
	return i+1 < len(lines) && strings.Contains(lines[i], "|") &&
		strings.Contains(lines[i+1], "|") && strings.Contains(lines[i+1], "-") && ruleRE.MatchString(lines[i+1])
}

func cells(ln string) []string {
	ln = strings.TrimSpace(ln)
	ln = strings.TrimPrefix(ln, "|")
	if strings.HasSuffix(ln, "|") && !strings.HasSuffix(ln, `\|`) {
		ln = ln[:len(ln)-1]
	}
	var out []string
	var b strings.Builder
	for i := 0; i < len(ln); i++ {
		switch {
		case ln[i] == '\\' && i+1 < len(ln) && ln[i+1] == '|':
			b.WriteByte('|')
			i++
		case ln[i] == '|':
			out = append(out, strings.TrimSpace(b.String()))
			b.Reset()
		default:
			b.WriteByte(ln[i])
		}
	}
	return append(out, strings.TrimSpace(b.String()))
}

func (fl *fileLinker) table(head, rule string, body []string) []caution.Span {
	aligns := cells(rule)
	n := len(cells(head))
	var rows [][][]caution.Span
	for _, ln := range append([]string{head}, body...) {
		cs := cells(ln)
		row := make([][]caution.Span, n)
		for c := range row {
			if c < len(cs) {
				row[c] = fl.appendInline(nil, cs[c])
			}
		}
		rows = append(rows, row)
	}
	widths := make([]int, n)
	for _, row := range rows {
		for c, cell := range row {
			widths[c] = max(widths[c], spanLen(cell))
		}
	}
	var out []caution.Span
	pad := func(k int) {
		if k > 0 {
			out = append(out, caution.Span{Text: strings.Repeat(" ", k), Mono: true})
		}
	}
	for r, row := range rows {
		if r > 0 {
			out = append(out, caution.Span{Text: "\n", Mono: true})
		}
		for c, cell := range row {
			if c > 0 {
				pad(2)
			}
			free := widths[c] - spanLen(cell)
			left := 0
			if c < len(aligns) {
				a := aligns[c]
				switch {
				case strings.HasPrefix(a, ":") && strings.HasSuffix(a, ":"):
					left = free / 2
				case strings.HasSuffix(a, ":"):
					left = free
				}
			}
			pad(left)
			for _, s := range cell {
				s.Mono = true
				s.Bold = s.Bold || r == 0
				out = append(out, s)
			}
			if c < n-1 {
				pad(free - left)
			}
		}
	}
	return out
}

func spanLen(spans []caution.Span) int {
	n := 0
	for _, s := range spans {
		n += utf8.RuneCountInString(s.Text)
	}
	return n
}

func (fl *fileLinker) appendInline(out []caution.Span, s string) []caution.Span {
	last := 0
	for {
		m, ok := nextMark(s, last)
		if !ok {
			break
		}
		if m.from > last {
			out = fl.appendLinks(out, caution.Span{Text: s[last:m.from]})
		}
		switch s[m.from] {
		case '`':
			out = fl.appendLinks(out, caution.Span{Text: s[m.from+1 : m.to-1], Mono: true, Bg: "$codeBg"})
		case '*':
			out = fl.appendLinks(out, caution.Span{Text: s[m.from+2 : m.to-2], Bold: true})
		default:
			out = append(out, fl.mdLink(s[m.from+1:m.label], s[m.label+2:m.close]))
		}
		last = m.to
	}
	if last < len(s) {
		out = fl.appendLinks(out, caution.Span{Text: s[last:]})
	}
	return out
}

func (fl *fileLinker) mdLink(label, target string) caution.Span {
	target = strings.TrimSpace(target)
	if bare, _, titled := strings.Cut(target, " "); titled {
		target = bare
	}
	target = strings.TrimSuffix(strings.TrimPrefix(target, "<"), ">")
	action, tip, ok := fl.target(target)
	if !ok {
		return caution.Span{Text: label}
	}
	sp := asLink(caution.Span{}, label, action)
	sp.Tip = tip
	return sp
}
