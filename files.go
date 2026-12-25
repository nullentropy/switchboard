package main

import (
	"log"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"time"

	caution "github.com/nullentropy/caution"

	"switchboard/platform"
)

var (
	pathRE = regexp.MustCompile("file://[^\\s<>\"'`]+" +
		`|(?:~|\.{1,2})?(?:/[\w.@+-]+)+/?(?::\d+){0,2}` +
		`|[\w.@+-]+(?:/[\w.@+-]+)+/?(?::\d+){0,2}` +
		`|[\w@+-][\w.@+-]*\.[A-Za-z]\w*(?::\d+){0,2}`)
	lineTailRE = regexp.MustCompile(`(?::\d+){1,2}$`)
)

const (
	statRetry = 5 * time.Second
	statWait  = 2 * time.Millisecond
	statKept  = 2048
)

type statSeen struct {
	ok bool
	at time.Time
}

type fileChecks struct {
	stat func(string) bool
	now  func() time.Time
	wait time.Duration
	late func()

	mu      sync.Mutex
	seen    map[string]statSeen
	asked   map[string]chan struct{}
	queue   []string
	running bool
	slow    bool
	unsure  int
	sweepAt int
}

func newFileChecks(stat func(string) bool) *fileChecks {
	return &fileChecks{stat: stat, now: time.Now, wait: statWait, seen: map[string]statSeen{}, asked: map[string]chan struct{}{}, sweepAt: statKept}
}

func onDisk(p string) bool {
	_, err := os.Stat(p)
	return err == nil
}

func (c *fileChecks) exists(p string) bool {
	c.mu.Lock()
	s, hit := c.seen[p]
	if hit && c.now().Sub(s.at) < statRetry {
		c.mu.Unlock()
		return s.ok
	}
	done := c.asked[p]
	if done == nil {
		done = make(chan struct{})
		c.asked[p] = done
		c.queue = append(c.queue, p)
		if !c.running {
			c.running = true
			go c.run()
		}
	}
	if c.slow {
		c.unsure++
		c.mu.Unlock()
		return s.ok
	}
	c.mu.Unlock()
	wait := time.NewTimer(c.wait)
	defer wait.Stop()
	select {
	case <-done:
	case <-wait.C:
		c.mu.Lock()
		defer c.mu.Unlock()
		if got, ok := c.seen[p]; ok && c.asked[p] != done {
			return got.ok
		}
		c.slow = true
		c.unsure++
		return s.ok
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.seen[p].ok
}

func (c *fileChecks) run() {
	for {
		c.mu.Lock()
		if len(c.queue) == 0 {
			late := c.slow && c.late != nil
			c.running, c.slow, c.queue = false, false, nil
			c.mu.Unlock()
			if late {
				c.late()
			}
			return
		}
		p := c.queue[0]
		c.queue = c.queue[1:]
		c.mu.Unlock()
		ok := c.stat(p)
		c.mu.Lock()
		now := c.now()
		c.seen[p] = statSeen{ok: ok, at: now}
		done := c.asked[p]
		delete(c.asked, p)
		if len(c.seen) >= c.sweepAt {
			for k, s := range c.seen {
				if now.Sub(s.at) >= statRetry {
					delete(c.seen, k)
				}
			}
			c.sweepAt = max(statKept, 2*len(c.seen))
		}
		c.mu.Unlock()
		close(done)
	}
}

type fileLinker struct {
	cwd, home string
	exists    func(string) bool
	checks    *fileChecks
}

func newFileLinker(m Meta) *fileLinker {
	if m.Host != "" || m.Cloud != nil {
		return nil
	}
	home, _ := os.UserHomeDir()
	c := newFileChecks(onDisk)
	return &fileLinker{cwd: m.Cwd, home: home, exists: c.exists, checks: c}
}

func (fl *fileLinker) unsure() int {
	if fl == nil || fl.checks == nil {
		return 0
	}
	fl.checks.mu.Lock()
	defer fl.checks.mu.Unlock()
	return fl.checks.unsure
}

func (fl *fileLinker) resolve(raw string) (string, bool) {
	p := raw
	if strings.IndexByte(raw, ':') >= 0 {
		p = lineTailRE.ReplaceAllString(raw, "")
	}
	switch {
	case strings.HasPrefix(p, "file://"):
		u, err := url.Parse(p)
		if err != nil || (u.Host != "" && u.Host != "localhost") {
			return "", false
		}
		p = u.Path
	case p == "~" || strings.HasPrefix(p, "~/"):
		if fl.home == "" {
			return "", false
		}
		p = filepath.Join(fl.home, p[1:])
	case !filepath.IsAbs(p):
		if fl.cwd == "" {
			return "", false
		}
		p = filepath.Join(fl.cwd, p)
	}
	if p == "" || !filepath.IsAbs(p) {
		return "", false
	}
	p = filepath.Clean(p)
	if !fl.exists(p) {
		return "", false
	}
	return p, true
}

func fileURL(p string) string { return (&url.URL{Scheme: "file", Path: p}).String() }

func pathStart(s string, at int) bool {
	if at == 0 {
		return true
	}
	c := s[at-1]
	return !(c == '_' || c == ':' || c == '/' || c == '\\' || c >= '0' && c <= '9' || c >= 'A' && c <= 'Z' || c >= 'a' && c <= 'z' || c >= 0x80)
}

func pathByte(c byte) bool {
	return c == '_' || c == '.' || c == '@' || c == '+' || c == '-' || c >= '0' && c <= '9' || c >= 'A' && c <= 'Z' || c >= 'a' && c <= 'z'
}

func mayHoldPath(s string) bool {
	for i := 0; i < len(s); i++ {
		switch s[i] {
		case '/':
			return true
		case '.':
			if i > 0 && i+1 < len(s) && pathByte(s[i-1]) && (s[i+1]|0x20 >= 'a' && s[i+1]|0x20 <= 'z') {
				return true
			}
		}
	}
	return false
}

func (fl *fileLinker) appendPaths(out []caution.Span, sp caution.Span) []caution.Span {
	if !mayHoldPath(sp.Text) {
		return append(out, sp)
	}
	had := len(out)
	last := 0
	for _, loc := range pathRE.FindAllStringIndex(sp.Text, -1) {
		if !pathStart(sp.Text, loc[0]) {
			continue
		}
		raw := trimURLTail(sp.Text[loc[0]:loc[1]])
		p, ok := fl.resolve(raw)
		if !ok {
			continue
		}
		if loc[0] > last {
			out = append(out, withText(sp, sp.Text[last:loc[0]]))
		}
		l := asLink(sp, raw, fileURL(p))
		l.Tip = p
		out = append(out, l)
		last = loc[0] + len(raw)
	}
	if last < len(sp.Text) || len(out) == had {
		out = append(out, withText(sp, sp.Text[last:]))
	}
	return out
}

func (fl *fileLinker) appendLinks(out []caution.Span, sp caution.Span) []caution.Span {
	switch {
	case fl == nil || sp.Action != "":
		return appendLinks(out, sp)
	case !strings.Contains(sp.Text, "://"):
		return fl.appendPaths(out, sp)
	}
	for _, s := range linkSpans(sp) {
		if s.Action != "" {
			out = append(out, s)
			continue
		}
		out = fl.appendPaths(out, s)
	}
	return out
}

func (fl *fileLinker) target(raw string) (string, string, bool) {
	if openableURL(raw) {
		return raw, raw, true
	}
	if fl == nil {
		return "", "", false
	}
	p, ok := fl.resolve(raw)
	if !ok {
		return "", "", false
	}
	return fileURL(p), p, true
}

func openFileLink(raw string) bool {
	u, err := url.Parse(raw)
	if err != nil || u.Scheme != "file" || u.Path == "" {
		return false
	}
	if _, err := os.Stat(u.Path); err != nil {
		return true
	}
	if err := platform.OpenFile(u.Path); err != nil {
		log.Printf("open %s: %v", u.Path, err)
	}
	return true
}
