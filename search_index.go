package main

import (
	"bufio"
	"cmp"
	"encoding/binary"
	"errors"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"
	"unicode"
	"unicode/utf8"

	"switchboard/driver"
	"switchboard/host"
	"switchboard/platform"
)

const (
	searchMagic   = "sbsearch1\n"
	searchShown   = 3
	searchWorkers = 4
	searchSnip    = 140
)

type searchRec struct {
	entry int
	kind  EntryKind
	at    time.Time
	tool  string
	text  string
	low   string
}

type searchHit struct {
	entry, n int
	kind     EntryKind
	at       time.Time
	tool     string
	snip     string
	marks    [][2]int
}

type sessionHits struct {
	a     *Agent
	hits  []searchHit
	total int
	last  time.Time
}

type indexState struct {
	mu               sync.Mutex
	cleared, revised int
	revs             []int
	offs             []int64
	size             int64
}

type searchIndex struct {
	mu    sync.Mutex
	files sync.RWMutex
	state map[*Agent]*indexState
	dir   func() string
}

var sessionSearch = &searchIndex{state: map[*Agent]*indexState{}, dir: searchDir}

func searchDir() string {
	if demoRun {
		return filepath.Join(os.TempDir(), "switchboard-demo-search")
	}
	base, err := platform.DataDir()
	if err != nil {
		return ""
	}
	return filepath.Join(base, "switchboard", "search")
}

func (x *searchIndex) path(a *Agent) string {
	dir := x.dir()
	id := a.meta().ID
	if dir == "" || id == "" || filepath.Base(id) != id {
		return ""
	}
	return filepath.Join(dir, id+".idx")
}

func (x *searchIndex) stateOf(a *Agent) *indexState {
	x.mu.Lock()
	defer x.mu.Unlock()
	st, ok := x.state[a]
	if !ok {
		st = &indexState{cleared: -1}
		x.state[a] = st
	}
	return st
}

func (x *searchIndex) known(a *Agent) bool {
	x.mu.Lock()
	defer x.mu.Unlock()
	return x.state[a] != nil
}

func searchRecord(e Entry, i int) (searchRec, bool) {
	text, _ := entryText(e)
	if strings.TrimSpace(text) == "" {
		return searchRec{}, false
	}
	tool := e.Tool
	if e.Kind == EntryUser {
		tool = e.From
	}
	return searchRec{entry: i, kind: e.Kind, at: e.At, tool: tool, text: text, low: strings.Map(unicode.ToLower, text)}, true
}

func appendRec(b []byte, r searchRec) []byte {
	b = binary.AppendUvarint(b, uint64(r.entry))
	b = binary.AppendUvarint(b, uint64(r.kind))
	var at int64
	if !r.at.IsZero() {
		at = r.at.Unix()
	}
	b = binary.AppendVarint(b, at)
	for _, s := range []string{r.tool, r.text, r.low} {
		b = binary.AppendUvarint(b, uint64(len(s)))
		b = append(b, s...)
	}
	return b
}

func readRecs(b []byte, each func(searchRec)) {
	if !strings.HasPrefix(string(b[:min(len(b), len(searchMagic))]), searchMagic) {
		return
	}
	b = b[len(searchMagic):]
	uv := func() (uint64, bool) {
		v, n := binary.Uvarint(b)
		if n <= 0 {
			return 0, false
		}
		b = b[n:]
		return v, true
	}
	str := func() (string, bool) {
		n, ok := uv()
		if !ok || n > uint64(len(b)) {
			return "", false
		}
		s := string(b[:n])
		b = b[n:]
		return s, true
	}
	for len(b) > 0 {
		var r searchRec
		e, ok1 := uv()
		k, ok2 := uv()
		at, n := binary.Varint(b)
		if !ok1 || !ok2 || n <= 0 {
			return
		}
		b = b[n:]
		var ok3, ok4, ok5 bool
		r.tool, ok3 = str()
		r.text, ok4 = str()
		r.low, ok5 = str()
		if !ok3 || !ok4 || !ok5 {
			return
		}
		r.entry, r.kind = int(e), EntryKind(k)
		if at != 0 {
			r.at = time.Unix(at, 0)
		}
		each(r)
	}
}

func (a *Agent) entriesFrom(cleared, revised int, revs []int) (int, int, int, []Entry) {
	a.mu.Lock()
	defer a.mu.Unlock()
	from := min(len(revs), len(a.Entries))
	switch {
	case cleared != a.cleared:
		from = 0
	case revised != a.revised:
		for i := range from {
			if a.Entries[i].Rev != revs[i] {
				from = i
				break
			}
		}
	}
	return a.cleared, a.revised, from, slices.Clone(a.Entries[from:])
}

func (x *searchIndex) refresh(a *Agent) error {
	file := x.path(a)
	if file == "" {
		return errors.New("no index folder")
	}
	st := x.stateOf(a)
	st.mu.Lock()
	defer st.mu.Unlock()
	cl, rv, from, es := a.entriesFrom(st.cleared, st.revised, st.revs)
	if cl == st.cleared && from == len(st.revs) && len(es) == 0 {
		st.revised = rv
		return nil
	}
	if cl != st.cleared {
		from = 0
	}
	var buf []byte
	offs := make([]int64, len(es))
	revs := make([]int, len(es))
	start := int64(len(searchMagic))
	if from > 0 {
		start = st.size
		if from < len(st.offs) {
			start = st.offs[from]
		}
	}
	for k, e := range es {
		offs[k], revs[k] = start+int64(len(buf)), e.Rev
		if r, ok := searchRecord(e, from+k); ok {
			buf = appendRec(buf, r)
		}
	}
	x.files.Lock()
	err := writeIndex(file, from == 0, start, buf)
	x.files.Unlock()
	if err != nil {
		st.cleared = -1
		return err
	}
	st.cleared, st.revised = cl, rv
	st.revs = append(st.revs[:from], revs...)
	st.offs = append(st.offs[:from], offs...)
	st.size = start + int64(len(buf))
	return nil
}

func writeIndex(file string, fresh bool, at int64, recs []byte) error {
	if err := os.MkdirAll(filepath.Dir(file), 0o700); err != nil {
		return err
	}
	f, err := os.OpenFile(file, os.O_RDWR|os.O_CREATE, 0o600)
	if err != nil {
		return err
	}
	defer f.Close()
	if fresh {
		recs = append([]byte(searchMagic), recs...)
		at = 0
	}
	if err := f.Truncate(at); err != nil {
		return err
	}
	_, err = f.WriteAt(recs, at)
	return err
}

func (x *searchIndex) settled(a *Agent) bool {
	m := a.meta()
	file := x.path(a)
	fi, err := os.Stat(file)
	return err == nil && !m.Archived.IsZero() && fi.ModTime().After(m.Archived)
}

func (x *searchIndex) build(h *Hub, a *Agent) error {
	if x.known(a) || a.entryCount() > 0 {
		return x.refresh(a)
	}
	if x.settled(a) {
		return nil
	}
	m := a.meta()
	if m.Host != "" && hostState(m.Host) != host.Connected {
		return errors.New(m.Host + " is not connected")
	}
	t := newAgent(h, m)
	if m.Launched {
		switch d := t.drv.(type) {
		case driver.Claude:
			if lines, err := claudeHistory(h, m, time.Time{}); err == nil {
				t.Replay(lines)
			}
		case *driver.Codex:
			if f, err := codexRollout(h, m); err == nil {
				d.ReplayRollout(t, f)
				f.Close()
			}
		}
	}
	file := x.path(a)
	if file == "" {
		return errors.New("no index folder")
	}
	var buf []byte
	for i, e := range t.Entries {
		if r, ok := searchRecord(e, i); ok {
			buf = appendRec(buf, r)
		}
	}
	x.files.Lock()
	defer x.files.Unlock()
	return writeIndex(file, true, 0, buf)
}

func codexHome(h *Hub, m Meta) string {
	var env []string
	if h != nil {
		env = h.Settings().accountEnv(m.Host, m.Account)
	}
	for _, kv := range env {
		if v, ok := strings.CutPrefix(kv, "CODEX_HOME="); ok && v != "" {
			return expandHome(v)
		}
	}
	if d := os.Getenv("CODEX_HOME"); d != "" {
		return expandHome(d)
	}
	home, _ := os.UserHomeDir()
	return filepath.Join(home, ".codex")
}

func codexRollout(h *Hub, m Meta) (io.ReadCloser, error) {
	if m.Host != "" {
		return nil, errors.New("codex sessions on hosts are not read back")
	}
	return openCodexRollout(codexHome(h, m), m.Thread)
}

func openCodexRollout(home, thread string) (io.ReadCloser, error) {
	file := driver.CodexRollout(home, thread)
	if file == "" {
		return nil, os.ErrNotExist
	}
	f, err := os.Open(file)
	if err != nil {
		return nil, err
	}
	return struct {
		io.Reader
		io.Closer
	}{bufio.NewReader(f), f}, nil
}

func (x *searchIndex) refreshAll(list []*Agent) {
	each(len(list), func(i int) { _ = x.refresh(list[i]) })
}

func (x *searchIndex) buildAll(h *Hub, list []*Agent) {
	each(len(list), func(i int) { _ = x.build(h, list[i]) })
}

func each(n int, fn func(int)) {
	work := make(chan int)
	var wg sync.WaitGroup
	for range min(searchWorkers, n) {
		wg.Go(func() {
			for i := range work {
				fn(i)
			}
		})
	}
	for i := range n {
		work <- i
	}
	close(work)
	wg.Wait()
}

func (x *searchIndex) unbuilt(list []*Agent) []*Agent {
	return slices.DeleteFunc(slices.Clone(list), func(a *Agent) bool { return x.known(a) || x.settled(a) })
}

func (x *searchIndex) prune(h *Hub) {
	dir := x.dir()
	names, err := os.ReadDir(dir)
	if err != nil {
		return
	}
	keep := map[string]bool{}
	for _, a := range append(h.Agents(), h.Archived()...) {
		keep[a.meta().ID+".idx"] = true
	}
	for _, n := range names {
		if !keep[n.Name()] {
			_ = os.Remove(filepath.Join(dir, n.Name()))
		}
	}
	x.mu.Lock()
	for a := range x.state {
		if !keep[a.meta().ID+".idx"] {
			delete(x.state, a)
		}
	}
	x.mu.Unlock()
}

func searchNeedle(q string) string {
	return strings.Map(unicode.ToLower, strings.TrimSpace(q))
}

func (x *searchIndex) scan(list []*Agent, needle string) []sessionHits {
	if utf8.RuneCountInString(needle) < findMinRunes {
		return nil
	}
	out := make([]sessionHits, len(list))
	each(len(list), func(i int) {
		file := x.path(list[i])
		if file == "" {
			return
		}
		x.files.RLock()
		b, err := os.ReadFile(file)
		x.files.RUnlock()
		if err == nil {
			out[i] = matchRecs(list[i], b, needle)
		}
	})
	return slices.DeleteFunc(out, func(s sessionHits) bool { return s.total == 0 })
}

func matchRecs(a *Agent, b []byte, needle string) sessionHits {
	s := sessionHits{a: a}
	type kept struct {
		r  searchRec
		rs [][2]int
	}
	var keep []kept
	readRecs(b, func(r searchRec) {
		if !strings.Contains(r.low, needle) {
			return
		}
		rs := findIn(nil, r.low, needle)
		s.total += len(rs)
		if r.at.After(s.last) {
			s.last = r.at
		}
		keep = append(keep, kept{r, rs})
		if len(keep) > searchShown {
			keep = keep[len(keep)-searchShown:]
		}
	})
	for _, k := range keep {
		h := searchHit{entry: k.r.entry, kind: k.r.kind, at: k.r.at, tool: k.r.tool}
		h.snip, h.marks = snipAround(k.r.text, k.rs)
		s.hits = append(s.hits, h)
	}
	return s
}

func snipAround(text string, rs [][2]int) (string, [][2]int) {
	r := []rune(text)
	if len(rs) == 0 || rs[0][1] > len(r) {
		return "", nil
	}
	start := max(0, rs[0][0]-searchSnip/3)
	end := min(len(r), start+searchSnip)
	start = max(0, min(start, end-searchSnip))
	piece := slices.Clone(r[start:end])
	for i, c := range piece {
		if unicode.IsSpace(c) {
			piece[i] = ' '
		}
	}
	pre, post := "", ""
	if start > 0 {
		pre = "…"
	}
	if end < len(r) {
		post = "…"
	}
	shift := len([]rune(pre)) - start
	var marks [][2]int
	for _, rg := range rs {
		if rg[0] >= start && rg[1] <= end {
			marks = append(marks, [2]int{rg[0] + shift, rg[1] + shift})
		}
	}
	return pre + string(piece) + post, marks
}

func newestHits(list []sessionHits, at func(*Agent) time.Time) {
	for i := range list {
		list[i].last = cmp.Or(list[i].last, at(list[i].a))
	}
	slices.SortStableFunc(list, func(x, y sessionHits) int { return y.last.Compare(x.last) })
}
