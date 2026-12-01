package main

import (
	"bufio"
	"io"
	"os"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"switchboard/platform"
)

type diffLine struct {
	kind     byte
	old, new int
	text     string
}

type fileDiff struct {
	path, oldPath  string
	status         byte
	added, deleted int
	binary         bool
	tooLarge       bool
	more           int
	lines          []diffLine
	changed        []diffLine
}

type changes struct {
	files          []fileDiff
	top, base      string
	from, tree     string
	notes          []placedNote
	added, deleted int
	noGit          bool
	err            string
	took           time.Duration
}

type diffLimits struct {
	fileLines, totalLines, lineBytes int
}

var changeLimits = diffLimits{fileLines: 10000, totalLines: 100000, lineBytes: 2000}

func firstCheckpoint(checkpoints []string) string {
	for _, sha := range checkpoints {
		if sha != "" {
			return sha
		}
	}
	return ""
}

func changeBase(top string, checkpoints []string) string {
	sha := firstCheckpoint(checkpoints)
	if sha == "" {
		return ""
	}
	if _, err := git(top, nil, "cat-file", "-e", sha+"^{commit}"); err != nil {
		return ""
	}
	if tree := withUpstream(top, sha); tree != "" {
		return tree
	}
	return sha + "^{tree}"
}

func withUpstream(top, cp string) string {
	up := upstreamRef(top)
	if up == "" {
		return ""
	}
	from, err := git(top, nil, "merge-base", cp, up)
	if err != nil {
		return ""
	}
	now, err := git(top, nil, "merge-base", "HEAD", up)
	if err != nil || now == from {
		return ""
	}
	tree, applied := cp, false
	for _, seg := range upstreamSegments(top, up, from, now) {
		if seg[0] == seg[1] {
			continue
		}
		out, err := git(top, nil, "merge-tree", "--write-tree", "--merge-base="+seg[0], tree, seg[1])
		if err != nil {
			return ""
		}
		tree, _, _ = strings.Cut(out, "\n")
		applied = true
	}
	if !applied {
		return ""
	}
	return tree
}

func upstreamSegments(top, up, from, now string) [][2]string {
	ancestor := func(a, b string) bool {
		_, err := git(top, nil, "merge-base", "--is-ancestor", a, b)
		return err == nil
	}
	var pushes [][2]string
	path, _ := git(top, nil, "rev-parse", "--path-format=absolute", "--git-path", "logs/"+up)
	b, _ := os.ReadFile(path)
	lines := strings.Split(strings.TrimSpace(string(b)), "\n")
	for _, line := range slices.Backward(lines[max(0, len(lines)-100):]) {
		head, msg, _ := strings.Cut(line, "\t")
		f := strings.Fields(head)
		if len(f) < 2 || ancestor(f[1], from) {
			break
		}
		if msg != "update by push" {
			continue
		}
		if strings.Trim(f[0], "0") == "" {
			f[0] = from
		}
		pushes = append(pushes, [2]string{f[0], f[1]})
	}
	segs, at := [][2]string{}, from
	for _, p := range slices.Backward(pushes) {
		if ancestor(at, p[0]) && ancestor(p[0], p[1]) && ancestor(p[1], now) {
			segs = append(segs, [2]string{at, p[0]})
			at = p[1]
		}
	}
	return append(segs, [2]string{at, now})
}

func computeChanges(dir string, checkpoints []string, lim diffLimits) changes {
	start := time.Now()
	top, err := git(dir, nil, "rev-parse", "--show-toplevel")
	if err != nil || top == "" {
		return changes{noGit: true}
	}
	base := changeBase(top, checkpoints)
	if base == "" {
		return changes{}
	}
	tree, err := snapshotTree(top)
	if err != nil {
		return changes{err: err.Error()}
	}
	cmd := platform.Command("git", "-C", top, "-c", "core.quotepath=off", "diff", "-M", "--no-color", "--no-ext-diff",
		"--no-textconv", "--src-prefix=a/", "--dst-prefix=b/", base, tree)
	out, err := cmd.StdoutPipe()
	if err != nil {
		return changes{err: err.Error()}
	}
	if err := cmd.Start(); err != nil {
		return changes{err: err.Error()}
	}
	slow := time.AfterFunc(time.Minute, func() { _ = cmd.Process.Kill() })
	files := parsePatch(out, lim)
	_, _ = io.Copy(io.Discard, out)
	werr := cmd.Wait()
	if !slow.Stop() {
		return changes{err: "git diff took longer than a minute"}
	}
	if werr != nil {
		return changes{err: "git diff: " + werr.Error()}
	}
	c := changes{files: files, top: top, base: firstCheckpoint(checkpoints), from: base, tree: tree, took: time.Since(start)}
	for _, f := range files {
		c.added += f.added
		c.deleted += f.deleted
	}
	return c
}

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

func clipBytes(s string, n int) string {
	if len(s) < n {
		return s
	}
	cut := n
	for cut > 0 && cut < len(s) && s[cut]&0xc0 == 0x80 {
		cut--
	}
	return s[:cut] + "…"
}

func parsePatch(r io.Reader, lim diffLimits) []fileDiff {
	br := bufio.NewReaderSize(r, 64<<10)
	var files []fileDiff
	var f *fileDiff
	inHunk := false
	oldNo, newNo, kept := 0, 0, 0
	keep := func(l diffLine) {
		switch {
		case f.tooLarge:
		case len(f.lines) >= lim.fileLines:
			f.more++
		default:
			f.lines = append(f.lines, l)
			kept++
		}
	}
	for {
		line, ok, err := readCapped(br, lim.lineBytes+1)
		if !ok {
			break
		}
		if strings.HasPrefix(line, "diff --git ") {
			files = append(files, fileDiff{status: 'M'})
			f = &files[len(files)-1]
			f.path = headerPath(strings.TrimPrefix(line, "diff --git "))
			f.tooLarge = kept >= lim.totalLines
			inHunk = false
			continue
		}
		if f == nil {
			continue
		}
		if strings.HasPrefix(line, "@@") {
			inHunk = true
			oldNo, newNo = hunkStart(line)
			keep(diffLine{kind: '@', text: clipBytes(line, lim.lineBytes)})
			continue
		}
		if !inHunk {
			switch {
			case strings.HasPrefix(line, "new file mode"):
				f.status = 'A'
			case strings.HasPrefix(line, "deleted file mode"):
				f.status = 'D'
			case strings.HasPrefix(line, "rename from "):
				f.status, f.oldPath = 'R', unquotePath(strings.TrimPrefix(line, "rename from "))
			case strings.HasPrefix(line, "rename to "):
				f.path = unquotePath(strings.TrimPrefix(line, "rename to "))
			case strings.HasPrefix(line, "Binary files "), line == "GIT binary patch":
				f.binary = true
			case strings.HasPrefix(line, "+++ "):
				if p := patchPath(line[4:], "b/"); p != "" {
					f.path = p
				}
			case strings.HasPrefix(line, "--- "):
				if p := patchPath(line[4:], "a/"); p != "" && f.status == 'D' {
					f.path = p
				}
			}
			continue
		}
		if line == "" {
			line = " "
		}
		text := clipBytes(line[1:], lim.lineBytes)
		switch line[0] {
		case '+':
			f.added++
			keep(diffLine{kind: '+', new: newNo, text: text})
			newNo++
		case '-':
			f.deleted++
			keep(diffLine{kind: '-', old: oldNo, text: text})
			oldNo++
		case ' ':
			keep(diffLine{kind: ' ', old: oldNo, new: newNo, text: text})
			oldNo++
			newNo++
		case '\\':
			keep(diffLine{kind: '\\', text: text})
		}
		if err != nil {
			break
		}
	}
	for i := range files {
		if files[i].tooLarge || files[i].binary {
			files[i].lines, files[i].more = nil, 0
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

type changeState struct {
	c       changes
	base    string
	have    bool
	running bool
	again   bool
}

var (
	changeMu     sync.Mutex
	changeStore  = map[*Agent]*changeState{}
	changeTimers = map[*Agent]*time.Timer{}
	changeSlots  = make(chan struct{}, 2)
)

const changeDelay = 400 * time.Millisecond

func (h *Hub) changesSoon(a *Agent) {
	if h == nil || a == nil || a == h.Dispatcher {
		return
	}
	changeMu.Lock()
	defer changeMu.Unlock()
	if changeTimers[a] != nil {
		return
	}
	changeTimers[a] = time.AfterFunc(changeDelay, func() {
		changeMu.Lock()
		delete(changeTimers, a)
		changeMu.Unlock()
		h.refreshChanges(a)
	})
}

func sessionBase(a *Agent) string {
	a.mu.Lock()
	defer a.mu.Unlock()
	return firstCheckpoint(a.Meta.Checkpoints)
}

func (h *Hub) changesOf(a *Agent) (changes, bool) {
	a.mu.Lock()
	base, notes := firstCheckpoint(a.Meta.Checkpoints), a.Meta.Notes
	a.mu.Unlock()
	changeMu.Lock()
	st := changeStore[a]
	if st == nil || !st.have || st.base != base {
		changeMu.Unlock()
		return changes{}, false
	}
	c := st.c
	changeMu.Unlock()
	c.notes = slices.DeleteFunc(slices.Clone(c.notes), func(p placedNote) bool {
		return !slices.ContainsFunc(notes, func(n Note) bool { return n.ID == p.ID })
	})
	return c, true
}

func (h *Hub) ensureChanges(a *Agent) {
	base := sessionBase(a)
	changeMu.Lock()
	st := changeStore[a]
	known := st != nil && (st.have && st.base == base || st.running)
	changeMu.Unlock()
	if !known {
		h.refreshChanges(a)
	}
}

func (h *Hub) refreshChanges(a *Agent) {
	if h == nil || a == nil || a == h.Dispatcher {
		return
	}
	changeMu.Lock()
	st := changeStore[a]
	if st == nil {
		st = &changeState{}
		changeStore[a] = st
	}
	if st.running {
		st.again = true
		changeMu.Unlock()
		return
	}
	st.running = true
	changeMu.Unlock()
	go func() {
		for {
			c := h.computeFor(a)
			changeMu.Lock()
			st.c, st.have, st.base = c, true, c.base
			again := st.again
			st.again, st.running = false, again
			changeMu.Unlock()
			h.each(func(v *View) { v.s.Update(func() { v.changesReady(a) }) })
			if !again {
				return
			}
		}
	}()
}

func (h *Hub) computeFor(a *Agent) changes {
	a.mu.Lock()
	dir, cps, notes := a.Meta.Cwd, slices.Clone(a.Meta.Checkpoints), a.Meta.Notes
	a.mu.Unlock()
	changeSlots <- struct{}{}
	c := computeChanges(dir, cps, changeLimits)
	<-changeSlots
	c.base = firstCheckpoint(cps)
	c = h.settleNotes(a, notes, c)
	h.settleTalks(a, c)
	return c
}

func (h *Hub) forgetChanges(a *Agent) {
	changeMu.Lock()
	if t := changeTimers[a]; t != nil {
		t.Stop()
		delete(changeTimers, a)
	}
	delete(changeStore, a)
	changeMu.Unlock()
}
