package repo

import (
	"bufio"
	"io"
	"strconv"
	"strings"
)

type DiffLine struct {
	Kind     byte
	Old, New int
	Text     string
}

type FileDiff struct {
	Path, OldPath  string
	Status         byte
	Added, Deleted int
	Binary         bool
	TooLarge       bool
	More           int
	Lines          []DiffLine
	Changed        []DiffLine
}

type DiffLimits struct {
	FileLines, TotalLines, LineBytes int
}

var ChangeLimits = DiffLimits{FileLines: 10000, TotalLines: 100000, LineBytes: LineBytes}

func readCapped(br *bufio.Reader, max int) (string, bool, error) {
	var b []byte
	for {
		chunk, more, err := br.ReadLine()
		if err != nil {
			return string(b), len(b) > 0, err
		}
		if room := max - len(b); room > 0 {
			b = append(b, chunk[:min(room, len(chunk))]...)
		}
		if !more {
			return string(b), true, nil
		}
	}
}

func ParsePatch(r io.Reader, lim DiffLimits) []FileDiff {
	br := bufio.NewReaderSize(r, 64<<10)
	var files []FileDiff
	var f *FileDiff
	inHunk := false
	oldNo, newNo, kept := 0, 0, 0
	keep := func(l DiffLine) {
		switch {
		case f.TooLarge:
		case len(f.Lines) >= lim.FileLines:
			f.More++
		default:
			f.Lines = append(f.Lines, l)
			kept++
		}
	}
	for {
		line, ok, err := readCapped(br, lim.LineBytes+1)
		if !ok {
			break
		}
		if strings.HasPrefix(line, "diff --git ") {
			files = append(files, FileDiff{Status: 'M'})
			f = &files[len(files)-1]
			f.Path = headerPath(strings.TrimPrefix(line, "diff --git "))
			f.TooLarge = kept >= lim.TotalLines
			inHunk = false
			continue
		}
		if f == nil {
			continue
		}
		if strings.HasPrefix(line, "@@") {
			inHunk = true
			oldNo, newNo = hunkStart(line)
			keep(DiffLine{Kind: '@', Text: ClipBytes(line, lim.LineBytes)})
			continue
		}
		if !inHunk {
			switch {
			case strings.HasPrefix(line, "new file mode"):
				f.Status = 'A'
			case strings.HasPrefix(line, "deleted file mode"):
				f.Status = 'D'
			case strings.HasPrefix(line, "rename from "):
				f.Status, f.OldPath = 'R', unquotePath(strings.TrimPrefix(line, "rename from "))
			case strings.HasPrefix(line, "rename to "):
				f.Path = unquotePath(strings.TrimPrefix(line, "rename to "))
			case strings.HasPrefix(line, "Binary files "), line == "GIT binary patch":
				f.Binary = true
			case strings.HasPrefix(line, "+++ "):
				if p := patchPath(line[4:], "b/"); p != "" {
					f.Path = p
				}
			case strings.HasPrefix(line, "--- "):
				if p := patchPath(line[4:], "a/"); p != "" && f.Status == 'D' {
					f.Path = p
				}
			}
			continue
		}
		if line == "" {
			line = " "
		}
		text := ClipBytes(line[1:], lim.LineBytes)
		switch line[0] {
		case '+':
			f.Added++
			keep(DiffLine{Kind: '+', New: newNo, Text: text})
			newNo++
		case '-':
			f.Deleted++
			keep(DiffLine{Kind: '-', Old: oldNo, Text: text})
			oldNo++
		case ' ':
			keep(DiffLine{Kind: ' ', Old: oldNo, New: newNo, Text: text})
			oldNo++
			newNo++
		case '\\':
			keep(DiffLine{Kind: '\\', Text: text})
		}
		if err != nil {
			break
		}
	}
	for i := range files {
		if files[i].TooLarge || files[i].Binary {
			files[i].Lines, files[i].More = nil, 0
		}
	}
	return files
}

func hunkStart(line string) (int, int) {
	f := strings.Fields(line)
	if len(f) < 3 {
		return 0, 0
	}
	num := func(s string) int {
		s, _, _ = strings.Cut(s[1:], ",")
		n, _ := strconv.Atoi(s)
		return n
	}
	return num(f[1]), num(f[2])
}

func unquotePath(s string) string {
	if strings.HasPrefix(s, `"`) {
		if u, err := strconv.Unquote(s); err == nil {
			return u
		}
	}
	return s
}

func patchPath(s, prefix string) string {
	s = unquotePath(strings.TrimSuffix(s, "\t"))
	if s == "/dev/null" {
		return ""
	}
	return strings.TrimPrefix(s, prefix)
}

func headerPath(rest string) string {
	if strings.HasPrefix(rest, `"`) {
		if i := strings.Index(rest, `" `); i > 0 {
			return patchPath(rest[i+2:], "b/")
		}
	}
	if n := len(rest) - 5; n > 0 && n%2 == 0 && strings.HasPrefix(rest, "a/") {
		return rest[len(rest)-n/2:]
	}
	if i := strings.LastIndex(rest, " b/"); i >= 0 {
		return rest[i+3:]
	}
	return rest
}

const (
	InlineDiffMax = 20
	diffContext   = 3
	lcsMaxCells   = 1 << 20
)

func SplitLines(s string) []string {
	if s == "" {
		return nil
	}
	return strings.Split(strings.TrimSuffix(s, "\n"), "\n")
}

func LineDiff(old, new string, numbered bool) []DiffLine {
	a, b := SplitLines(old), SplitLines(new)
	pre := 0
	for pre < len(a) && pre < len(b) && a[pre] == b[pre] {
		pre++
	}
	suf := 0
	for suf < len(a)-pre && suf < len(b)-pre && a[len(a)-1-suf] == b[len(b)-1-suf] {
		suf++
	}
	var out []DiffLine
	o, n := 1, 1
	emit := func(kind byte, text string) {
		l := DiffLine{Kind: kind, Text: ClipBytes(text, ChangeLimits.LineBytes)}
		if numbered {
			switch kind {
			case '-':
				l.Old = o
			case '+':
				l.New = n
			default:
				l.Old, l.New = o, n
			}
		}
		if kind != '+' {
			o++
		}
		if kind != '-' {
			n++
		}
		out = append(out, l)
	}
	for _, s := range a[:pre] {
		emit(' ', s)
	}
	midA, midB := a[pre:len(a)-suf], b[pre:len(b)-suf]
	for _, op := range lcsOps(midA, midB) {
		emit(op.kind, op.text)
	}
	for _, s := range a[len(a)-suf:] {
		emit(' ', s)
	}
	return trimContext(out)
}

type lineOp struct {
	kind byte
	text string
}

func lcsOps(a, b []string) []lineOp {
	var ops []lineOp
	if len(a)*len(b) > lcsMaxCells {
		for _, s := range a {
			ops = append(ops, lineOp{'-', s})
		}
		for _, s := range b {
			ops = append(ops, lineOp{'+', s})
		}
		return ops
	}
	w := len(b) + 1
	t := make([]int32, (len(a)+1)*w)
	for i := len(a) - 1; i >= 0; i-- {
		for j := len(b) - 1; j >= 0; j-- {
			if a[i] == b[j] {
				t[i*w+j] = t[(i+1)*w+j+1] + 1
			} else {
				t[i*w+j] = max(t[(i+1)*w+j], t[i*w+j+1])
			}
		}
	}
	i, j := 0, 0
	for i < len(a) || j < len(b) {
		switch {
		case i < len(a) && j < len(b) && a[i] == b[j]:
			ops = append(ops, lineOp{' ', a[i]})
			i++
			j++
		case i < len(a) && (j == len(b) || t[(i+1)*w+j] >= t[i*w+j+1]):
			ops = append(ops, lineOp{'-', a[i]})
			i++
		default:
			ops = append(ops, lineOp{'+', b[j]})
			j++
		}
	}
	return ops
}

func trimContext(lines []DiffLine) []DiffLine {
	near := make([]bool, len(lines))
	for i, l := range lines {
		if l.Kind == ' ' {
			continue
		}
		for k := max(0, i-diffContext); k <= min(len(lines)-1, i+diffContext); k++ {
			near[k] = true
		}
	}
	var out []DiffLine
	gap := false
	for i, l := range lines {
		if !near[i] {
			gap = true
			continue
		}
		if gap {
			out = append(out, DiffLine{Kind: '@', Text: "⋯"})
			gap = false
		}
		out = append(out, l)
	}
	if gap {
		out = append(out, DiffLine{Kind: '@', Text: "⋯"})
	}
	return out
}

func AllLines(kind byte, text string, numbered bool) []DiffLine {
	var out []DiffLine
	for i, s := range SplitLines(text) {
		l := DiffLine{Kind: kind, Text: ClipBytes(s, ChangeLimits.LineBytes)}
		if numbered && kind == '+' {
			l.New = i + 1
		} else if numbered {
			l.Old = i + 1
		}
		out = append(out, l)
	}
	return out
}

func EditFile(path string, lines []DiffLine) FileDiff {
	f := FileDiff{Path: path}
	for _, l := range lines {
		switch l.Kind {
		case '+':
			f.Added++
		case '-':
			f.Deleted++
		}
	}
	for _, l := range lines {
		if (l.Kind == '+' || l.Kind == '-') && len(f.Changed) < ChangeLimits.FileLines {
			f.Changed = append(f.Changed, l)
		}
	}
	keep := min(len(lines), InlineDiffMax+1)
	f.Lines, f.More = lines[:keep:keep], len(lines)-keep
	return f
}
