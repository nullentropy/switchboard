package main

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"switchboard/driver"
	"switchboard/host"
	"switchboard/hostd"
	"switchboard/repo"
)

func TestAdoptedCodexGetsEarlierTurns(t *testing.T) {
	h := testHub(t, nil, "")
	a := wallSession(t, h, Meta{Title: "codex", Provider: "codex", Cwd: t.TempDir()})
	lines := []hostd.LogLine{
		{Seq: 1, In: true, Data: []byte(`{"id":1,"method":"initialize","params":{}}`)},
		{Seq: 2, Data: []byte(`{"id":1,"result":{}}`)},
		{Seq: 3, In: true, Data: []byte(`{"id":2,"method":"thread/resume","params":{"threadId":"th1"}}`)},
		{Seq: 4, Data: []byte(`{"id":2,"result":{"thread":{"id":"th1","turns":[{"items":[{"type":"userMessage","id":"u1","content":[{"type":"text","text":"earlier question"}]},{"type":"agentMessage","id":"m1","text":"earlier answer"}]}]}}}`)},
	}
	d := a.drv.(*driver.Codex)
	a.Event(func() bool { d.ReplayThread(a, lines); return true })
	if got := lastAssistant(a.Snapshot()); got != "earlier answer" {
		t.Fatalf("entries %+v", a.Snapshot().Entries)
	}
}

func TestChangesKeepResultHostAway(t *testing.T) {
	h := testHub(t, nil, "")
	a := wallSession(t, h, Meta{Title: "far", Cwd: "/srv/app", Host: "gone-host"})
	holdChanges(a, &changeState{have: true, c: changes{on: "gone-host", files: []repo.FileDiff{{Path: "a.go"}}}})
	t.Cleanup(func() { h.forgetChanges(a) })
	c := h.computeFor(a)
	if !c.stale || len(c.files) != 1 {
		t.Fatalf("changes %+v", c)
	}
}

type switchHost struct {
	host.Local
	name string
	mu   sync.Mutex
	st   host.State
}

func (s *switchHost) Name() string  { return s.name }
func (s *switchHost) IsLocal() bool { return false }
func (s *switchHost) State() host.State {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.st
}
func (s *switchHost) set(st host.State) {
	s.mu.Lock()
	s.st = st
	s.mu.Unlock()
}

func TestIdleMessageGoesOnReconnect(t *testing.T) {
	t.Setenv("SWITCHBOARD_FAKE", "claude")
	self, _ := os.Executable()
	bin := t.TempDir()
	if err := os.Symlink(self, filepath.Join(bin, "claude")); err != nil {
		t.Fatal(err)
	}
	sh := &switchHost{name: "flaky", st: host.Unreachable}
	hosts.put(sh)
	t.Cleanup(func() { hosts.drop("flaky") })
	h := testHub(t, nil, "")
	h.UpdateSettings(func(s *Settings) {
		s.Hosts = []HostConfig{{Name: "flaky", Kind: "ssh", Target: "x", Accounts: []Account{{Name: "fake", Env: map[string]string{"PATH": bin + ":/usr/bin:/bin"}}}}}
	})
	sh.set(host.Connected)
	a, err := h.New(Meta{Title: "patient", Cwd: t.TempDir(), Host: "flaky", Account: "fake", Mode: "default"}, false)
	if err != nil {
		t.Fatal(err)
	}
	sh.set(host.Unreachable)
	t.Cleanup(a.Stop)
	a.Send("run the tests")
	s := a.Snapshot()
	if len(s.Queued) != 1 || s.State == Failed || s.State == Working {
		t.Fatalf("while away: %s, %d queued, err %q", s.State, len(s.Queued), s.Err)
	}
	if text, _ := statusLine(s.Status); !strings.Contains(text, "1 message pending") || !strings.Contains(text, "Offline") {
		t.Fatalf("status %q", text)
	}
	sh.set(host.Connected)
	h.hostStateChanged("flaky", host.Connected)
	waitFor(t, a, "the queued message reaching the agent", func(s Snapshot) bool { return s.State == NeedsYou && len(s.Queued) == 0 })
}

func TestAdoptedGeminiRebuildsHistory(t *testing.T) {
	h := testHub(t, nil, "")
	a := wallSession(t, h, Meta{Title: "gem", Provider: "gemini", Cwd: t.TempDir()})
	d := a.drv.(*driver.Gemini)
	lines := []hostd.LogLine{
		{Seq: 1, In: true, Data: []byte(`{"jsonrpc":"2.0","id":1,"method":"initialize","params":{}}`)},
		{Seq: 2, Data: []byte(`{"jsonrpc":"2.0","id":1,"result":{}}`)},
		{Seq: 3, In: true, Data: []byte(`{"jsonrpc":"2.0","id":2,"method":"session/load","params":{"sessionId":"s1"}}`)},
		{Seq: 4, Data: []byte(`{"jsonrpc":"2.0","method":"session/update","params":{"sessionId":"s1","update":{"sessionUpdate":"user_message_chunk","content":{"type":"text","text":"earlier question"}}}}`)},
		{Seq: 5, Data: []byte(`{"jsonrpc":"2.0","method":"session/update","params":{"sessionId":"s1","update":{"sessionUpdate":"agent_message_chunk","content":{"type":"text","text":"earlier answer"}}}}`)},
		{Seq: 6, Data: []byte(`{"jsonrpc":"2.0","id":2,"result":{}}`)},
		{Seq: 7, In: true, Data: []byte(`{"jsonrpc":"2.0","id":3,"method":"session/prompt","params":{"sessionId":"s1"}}`)},
		{Seq: 8, Data: []byte(`{"jsonrpc":"2.0","method":"session/update","params":{"sessionId":"s1","update":{"sessionUpdate":"agent_message_chunk","content":{"type":"text","text":"new answer"}}}}`)},
	}
	if !driver.OpenTurn(d, lines) {
		t.Fatal("the unanswered prompt does not read as an open turn")
	}
	p := driver.NewProc(a, "", "", 0)
	read := d.AdoptLines(a, lines, lineFunc(a, p), 0)
	for _, l := range lines {
		if !l.In {
			read(l.Data)
		}
	}
	read([]byte(`{"jsonrpc":"2.0","id":3,"result":{"stopReason":"end_turn"}}`))
	s := a.Snapshot()
	var texts []string
	for _, e := range s.Entries {
		texts = append(texts, e.Text)
	}
	if strings.Join(texts, "|") != "earlier question|earlier answer|new answer" || s.State != Done {
		t.Fatalf("%s %q", s.State, texts)
	}
}

func TestRemoteRemoveDropsTranscript(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	t.Setenv("XDG_DATA_HOME", "")
	h := testHub(t, nil, "")
	a := wallSession(t, h, Meta{Title: "far", Cwd: "/srv/app", Host: "gone-host"})
	c := transcriptCache(a.Meta)
	_ = os.MkdirAll(filepath.Dir(c), 0o700)
	_ = os.WriteFile(c, []byte("{}\n"), 0o600)
	h.Remove(a, false)
	if _, err := os.Stat(c); err == nil {
		t.Fatal("the cached transcript is still there")
	}
}

func TestLinkDropInterruptsBackground(t *testing.T) {
	h := testHub(t, nil, "")
	for _, tc := range []struct {
		before State
		want   State
	}{{Done, Done}, {Background, Interrupted}, {Working, Interrupted}} {
		a := wallSession(t, h, Meta{Title: "far", Cwd: "/srv/app", Host: "gone-host"})
		p, hp := runningProc(a)
		hp.lost = true
		hp.exit(p)
		a.mu.Lock()
		a.p, a.State = p, tc.before
		a.mu.Unlock()
		a.Exited(p, errors.New("exit status 255"))
		s := a.Snapshot()
		if s.State != tc.want {
			t.Errorf("%s: became %s, want %s", tc.before, s.State, tc.want)
		}
		if tc.before == Background && s.Meta.Last != "background" {
			t.Errorf("background work: last %q", s.Meta.Last)
		}
	}
}

func TestHostSymlinkNeedsApproval(t *testing.T) {
	sh := &switchHost{name: "linked", st: host.Connected}
	hosts.put(sh)
	t.Cleanup(func() { hosts.drop("linked") })
	known, outside := t.TempDir(), t.TempDir()
	_ = os.Mkdir(filepath.Join(known, "sub"), 0o755)
	if err := os.Symlink(outside, filepath.Join(known, "link")); err != nil {
		t.Fatal(err)
	}
	h := testHub(t, nil, "")
	h.UpdateSettings(func(s *Settings) {
		s.Hosts = []HostConfig{{Name: "linked", Kind: "ssh", Target: "x", Repos: []RepoMap{{Local: "/l", Remote: known}}}}
	})
	if !h.knownFolder("linked", filepath.Join(known, "sub")) {
		t.Fatal("a folder inside the known repo needs approval")
	}
	if h.knownFolder("linked", filepath.Join(known, "link")) {
		t.Fatal("a symlink out of the known repo passed without approval")
	}
	dir, err := h.startFolder("linked", filepath.Join(known, "link"))
	real, _ := filepath.EvalSymlinks(outside)
	if err != nil || dir != real {
		t.Fatalf("start folder %q %v, want the resolved %q", dir, err, real)
	}
}

func TestRemovedCleanupSurvivesQuit(t *testing.T) {
	state := filepath.Join(t.TempDir(), "state.json")
	h := testHub(t, nil, state)
	a := wallSession(t, h, Meta{Title: "far", Cwd: "/srv/app/wt", Repo: "/srv/app", Worktree: "/srv/app/wt", WorkBranch: "switchboard/x", Host: "gone-host"})
	h.Remove(a, true)
	h.save()
	h2 := testHub(t, nil, state)
	h2.mu.Lock()
	n := len(h2.cleanups)
	h2.mu.Unlock()
	if n != 1 {
		t.Fatalf("%d cleanups after the restart", n)
	}
}

func TestConnectedHostRunsQueuedWork(t *testing.T) {
	sh := &switchHost{name: "near", st: host.Connected}
	hosts.put(sh)
	t.Cleanup(func() { hosts.drop("near") })
	h := testHub(t, nil, "")
	ran := make(chan struct{})
	h.queueOnHost("near", func() { close(ran) })
	select {
	case <-ran:
	case <-time.After(5 * time.Second):
		t.Fatal("the work waits for a reconnect that may never come")
	}
}

func TestAdoptAfterStopStaysStopped(t *testing.T) {
	h := testHub(t, nil, "")
	a := wallSession(t, h, Meta{Title: "far", Cwd: "/srv/app", Host: "away", HostProc: "b:p1"})
	a.Stop()
	p := driver.NewProc(a, "", "", 0)
	if _, ok := a.finishAdopt(p, false, nil); ok {
		t.Fatal("the adopt took over a session the user stopped")
	}
	if s := a.Snapshot(); a.proc() != nil || s.State != Ended || s.Meta.HostProc != "" {
		t.Fatalf("after the adopt: %s, process %v, %q", s.State, a.proc() != nil, s.Meta.HostProc)
	}
}

func TestUnreachableCleanupIsKept(t *testing.T) {
	away := hostd.NewHost("gone-away", &switchHost{name: "gone-away", st: host.Unreachable}, "", nil)
	hosts.put(away)
	t.Cleanup(func() { hosts.drop("gone-away") })
	h := testHub(t, nil, "")
	h.queueCleanupLoaded(pendingCleanup{Meta: Meta{ID: "s1", Host: "gone-away"}, Proc: "b:p1"})
	h.flushHostQueue("gone-away")
	time.Sleep(500 * time.Millisecond)
	h.mu.Lock()
	n := len(h.cleanups)
	h.mu.Unlock()
	if n != 1 {
		t.Fatal("a cleanup that could not end its process was dropped")
	}
}

func TestAdoptedLogTracksBackground(t *testing.T) {
	h := testHub(t, nil, "")
	a := wallSession(t, h, Meta{Title: "far", Cwd: "/srv/app", Host: "away"})
	a.mu.Lock()
	a.replaying, a.liveReplay = true, true
	a.mu.Unlock()
	claudeSays(a, map[string]any{"type": "system", "subtype": "task_started", "tool_use_id": "t1", "task_type": "local_bash", "is_backgrounded": true, "description": "make watch"})
	a.mu.Lock()
	a.TurnEnd("")
	state := a.State
	a.mu.Unlock()
	if state != Background {
		t.Fatalf("after the replayed turn: %s", state)
	}
}

func TestQuietHelperEndIsNotCrash(t *testing.T) {
	h := testHub(t, nil, "")
	for _, tc := range []struct {
		before State
		want   State
	}{{Done, Done}, {NeedsYou, Interrupted}} {
		a := wallSession(t, h, Meta{Title: "quiet", Cwd: "/srv/app", Host: "gone-host"})
		p, hp := runningProc(a)
		hp.reaped = true
		hp.exit(p)
		a.mu.Lock()
		a.p, a.State = p, tc.before
		a.mu.Unlock()
		a.Exited(p, errors.New("signal: killed"))
		s := a.Snapshot()
		if s.State != tc.want || s.Err != "" {
			t.Errorf("%s: became %s (%q), want %s", tc.before, s.State, s.Err, tc.want)
		}
		if !slices.ContainsFunc(s.Entries, func(e Entry) bool { return strings.Contains(e.Text, "quiet") }) {
			t.Errorf("%s: no note says why it ended", tc.before)
		}
	}
}

func TestQuitBeforeHostKeepsHelpers(t *testing.T) {
	h := testHub(t, nil, "")
	h.UpdateSettings(func(s *Settings) { s.Hosts = []HostConfig{{Name: "notyet", Kind: "ssh", Target: "x"}} })
	a := wallSession(t, h, Meta{Title: "far", Cwd: "/srv", Host: "notyet", HostProc: "b:p1"})
	h.StopAll()
	h.mu.Lock()
	n := len(h.cleanups)
	h.mu.Unlock()
	if s := a.Snapshot(); n != 0 || s.Meta.HostProc != "b:p1" {
		t.Fatalf("a quit before the host was set up queued %d cleanups and left HostProc %q", n, s.Meta.HostProc)
	}
}

func TestConcurrentAdoptsShareConn(t *testing.T) {
	var dials atomic.Int32
	old := dialOldHelper
	dialOldHelper = func(ctx context.Context, cur *hostd.Host, build string) (*hostd.Host, error) {
		dials.Add(1)
		time.Sleep(200 * time.Millisecond)
		return hostd.NewHost(cur.Name(), &host.Local{}, build, nil), nil
	}
	t.Cleanup(func() { dialOldHelper = old })
	h := testHub(t, nil, "")
	cur := hostd.NewHost("twice", &host.Local{}, "", nil)
	got := make(chan *hostd.Host, 2)
	for range 2 {
		go func() {
			hh, _ := h.oldHelper(context.Background(), cur, "b1")
			got <- hh
		}()
	}
	a, b := <-got, <-got
	if a != b || dials.Load() != 1 {
		t.Fatalf("%d connections to one older helper", dials.Load())
	}
}

func TestStoppedStaysStoppedOnReturn(t *testing.T) {
	t.Setenv("SWITCHBOARD_FAKE", "claude")
	self, _ := os.Executable()
	bin := t.TempDir()
	if err := os.Symlink(self, filepath.Join(bin, "claude")); err != nil {
		t.Fatal(err)
	}
	sh := &switchHost{name: "flaky2", st: host.Connected}
	hosts.put(sh)
	t.Cleanup(func() { hosts.drop("flaky2") })
	h := testHub(t, nil, "")
	h.UpdateSettings(func(s *Settings) {
		s.Hosts = []HostConfig{{Name: "flaky2", Kind: "ssh", Target: "x", Accounts: []Account{{Name: "fake", Env: map[string]string{"PATH": bin + ":/usr/bin:/bin"}}}}}
	})
	a, err := h.New(Meta{Title: "stopped", Cwd: t.TempDir(), Host: "flaky2", Account: "fake", Mode: "default"}, false)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(a.Stop)
	sh.set(host.Unreachable)
	a.Send("run the tests")
	a.Stop()
	sh.set(host.Connected)
	h.hostStateChanged("flaky2", host.Connected)
	time.Sleep(time.Second)
	if s := a.Snapshot(); s.State != Ended || a.proc() != nil || len(s.Queued) != 1 {
		t.Fatalf("after the host returned: %s, process %v, %d queued", s.State, a.proc() != nil, len(s.Queued))
	}
}

func TestCutLogSettlesOldQuestions(t *testing.T) {
	lines := []hostd.LogLine{
		{Seq: 1, In: true, Data: []byte(`{"type":"user","message":{"role":"user","content":"go"}}`)},
		{Seq: 2, Data: []byte(`{"type":"control_request","request_id":"before","request":{"subtype":"can_use_tool"}}`)},
		{Seq: 3, In: true, Data: []byte(`{"id":4,"method":"x"}`)},
		{Seq: 9, Data: []byte(`{"type":"control_request","request_id":"after","request":{"subtype":"can_use_tool"}}`)},
	}
	answered, next := adoptAnswers(lines)
	if !answered["before"] || answered["after"] || next != 4+5 {
		t.Fatalf("answered %v, next request id %d", answered, next)
	}
	if !driver.OpenTurn(driver.Claude{}, lines) {
		t.Fatal("a turn with no end after the gap does not read as open")
	}
	ended := append(slices.Clone(lines), hostd.LogLine{Seq: 10, Data: []byte(`{"type":"result"}`)})
	if driver.OpenTurn(driver.Claude{}, ended) {
		t.Fatal("a turn that ended after the gap reads as open")
	}
}
