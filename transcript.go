package main

import (
	"bytes"
	"context"
	"io"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"strings"
	"switchboard/driver"
	"switchboard/platform"
	"time"
)

func (a *Agent) Replay(lines []driver.ReplayLine) {
	a.replaying = true
	defer func() { a.replaying = false }()
	for _, l := range lines {
		if !l.At.IsZero() {
			a.lastAt = l.At
		}
		if l.Msg == nil {
			continue
		}
		n := len(a.Entries)
		driver.ClaudeReplayLine(a, l.Msg)
		for i := n; i < len(a.Entries); i++ {
			a.Entries[i].At = a.lastAt
		}
	}
	a.State = Ended
	a.Activity = ""
}

var slugRE = regexp.MustCompile(`[^a-zA-Z0-9]`)

func claudeConfigDir(h *Hub, m Meta) string {
	var env []string
	if h != nil {
		env = h.Settings().accountEnv(m.Host, m.Account)
	}
	for _, kv := range env {
		if v, ok := strings.CutPrefix(kv, "CLAUDE_CONFIG_DIR="); ok && v != "" {
			return remoteHome(m.Host, v)
		}
	}
	if m.Host == "" {
		if d := os.Getenv("CLAUDE_CONFIG_DIR"); d != "" {
			return expandHome(d)
		}
		home, _ := os.UserHomeDir()
		return filepath.Join(home, ".claude")
	}
	if d := hostLoginVar(m.Host, "CLAUDE_CONFIG_DIR"); d != "" {
		return remoteHome(m.Host, d)
	}
	return remoteHome(m.Host, "~/.claude")
}

func hostLoginVar(on, key string) string {
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	info, err := hosts.get(on).Info(ctx)
	if err != nil {
		return ""
	}
	for _, kv := range info.Env {
		if v, ok := strings.CutPrefix(kv, key+"="); ok {
			return v
		}
	}
	return ""
}

func claudeProjectDirIn(conf, realCwd string) string {
	return filepath.Join(conf, "projects", slugRE.ReplaceAllString(realCwd, "-"))
}

func claudeProjectDirOn(conf, realCwd string) string {
	return path.Join(conf, "projects", slugRE.ReplaceAllString(realCwd, "-"))
}

func claudeTranscriptFile(ctx context.Context, h *Hub, m Meta) string {
	if m.Host == "" {
		return filepath.Join(claudeProjectDirIn(claudeConfigDir(h, m), realPath(m.Cwd)), m.ID+".jsonl")
	}
	cwd, err := hosts.get(m.Host).RealPath(ctx, m.Cwd)
	if err != nil {
		cwd = path.Clean(m.Cwd)
	}
	return claudeProjectDirOn(claudeConfigDir(h, m), cwd) + "/" + m.ID + ".jsonl"
}

func claudeTranscript(h *Hub, m Meta) (io.ReadCloser, error) {
	if m.Host == "" {
		return os.Open(claudeTranscriptFile(context.Background(), h, m))
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	hh := hosts.get(m.Host)
	file := claudeTranscriptFile(ctx, h, m)
	st, err := hh.Stat(ctx, file)
	if err != nil {
		return nil, err
	}
	cache := transcriptCache(m)
	if cache != "" {
		if cst, err := os.Stat(cache); err == nil && cst.Size() == st.Size && cst.ModTime().Equal(st.Mod) {
			return os.Open(cache)
		}
	}
	b, err := hh.ReadFile(ctx, file, 0)
	if err != nil {
		return nil, err
	}
	if cache != "" {
		_ = os.MkdirAll(filepath.Dir(cache), 0o700)
		if os.WriteFile(cache, b, 0o600) == nil {
			_ = os.Chtimes(cache, st.Mod, st.Mod)
		}
	}
	return io.NopCloser(bytes.NewReader(b)), nil
}

func claudeHistory(h *Hub, m Meta, until time.Time) ([]driver.ReplayLine, error) {
	f, err := claudeTranscript(h, m)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	return driver.ReadTranscript(f, until), nil
}

func transcriptCache(m Meta) string {
	base, err := platform.DataDir()
	if err != nil {
		return ""
	}
	return filepath.Join(base, "switchboard", "transcripts", slug(m.Host), m.ID+".jsonl")
}

func lineTime(m map[string]any) (time.Time, bool) {
	ts, _ := m["timestamp"].(string)
	at, err := time.Parse(time.RFC3339, ts)
	return at, err == nil
}
