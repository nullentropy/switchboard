package driver

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"strconv"
	"sync"
	"sync/atomic"
	"time"

	"switchboard/host"
)

type Proc struct {
	hp        host.Proc
	stderr    interface{ String() string }
	done      chan struct{}
	lost      bool
	reaped    bool
	on        string
	title     string
	connected func(on string) bool
	ready     chan struct{}
	muted     atomic.Bool
	dmu       sync.Mutex
	deferred  [][]byte

	rmu     sync.Mutex
	nextID  int
	waits   map[string]chan rpcMsg
	rpcTag  bool
	noSteer atomic.Bool
}

type rpcError struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
}

func (e *rpcError) Error() string { return e.Message }

type rpcMsg struct {
	ID     json.RawMessage `json:"id,omitempty"`
	Method string          `json:"method,omitempty"`
	Params json.RawMessage `json:"params,omitempty"`
	Result json.RawMessage `json:"result,omitempty"`
	Error  *rpcError       `json:"error,omitempty"`
}

var errExited = errors.New("the process exited")

type stderrOf struct{ hp host.Proc }

func (s stderrOf) String() string { return s.hp.Stderr() }

func NewProc(s Session, on, title string, nextID int) *Proc {
	return &Proc{done: make(chan struct{}), waits: map[string]chan rpcMsg{}, on: on, title: title, connected: s.Connected, nextID: nextID, ready: make(chan struct{})}
}

func StartProc(s Session, bin string, args []string, onLine func(p *Proc, line []byte)) (*Proc, error) {
	s.Lock()
	m := s.Config()
	s.Unlock()
	p := NewProc(s, m.Host, m.Title, 0)
	hp, err := s.Start(append([]string{bin}, args...), func(line []byte) { onLine(p, line) })
	if err != nil {
		return nil, err
	}
	p.Attach(hp)
	if ref, ok := hp.(interface{ Ref() string }); ok {
		s.Lock()
		s.SetHostProc(ref.Ref())
		s.Unlock()
		go s.Save()
	}
	go func() {
		err := p.Wait(hp)
		s.Exited(p, err)
	}()
	return p, nil
}

func (p *Proc) Attach(hp host.Proc) {
	p.hp, p.stderr = hp, stderrOf{hp}
	close(p.ready)
}

func (p *Proc) Wait(hp host.Proc) error {
	<-hp.Done()
	err := hp.Err()
	p.lost = hp.Lost()
	if r, ok := hp.(interface{ Reaped() bool }); ok {
		p.reaped = r.Reaped()
	}
	close(p.done)
	return err
}

func (p *Proc) Mute(on bool) { p.muted.Store(on) }

func (p *Proc) Done() <-chan struct{} { return p.done }

func (p *Proc) HostProc() host.Proc { return p.hp }

func (p *Proc) Lost() bool { return p.lost }

func (p *Proc) Reaped() bool { return p.reaped }

func (p *Proc) Stderr() string { return p.stderr.String() }

func (p *Proc) WriteJSON(v any) error {
	if p == nil {
		return errExited
	}
	b, err := json.Marshal(v)
	if err != nil {
		return err
	}
	if p.muted.Load() {
		p.dmu.Lock()
		p.deferred = append(p.deferred, b)
		p.dmu.Unlock()
		return nil
	}
	if p.ready != nil {
		select {
		case <-p.ready:
		case <-p.done:
			return errExited
		}
	}
	if p.hp == nil {
		return errExited
	}
	return p.hp.Write(append(b, '\n'))
}

func (p *Proc) CloseInput() {
	if p.hp != nil {
		_ = p.hp.CloseInput()
	}
}

func (p *Proc) Stop() {
	p.CloseInput()
	go func() {
		select {
		case <-p.done:
		case <-time.After(3 * time.Second):
			if p.hp != nil {
				p.hp.Kill()
			}
		}
	}()
}

func (p *Proc) envelope(m map[string]any) map[string]any {
	if p.rpcTag {
		m["jsonrpc"] = "2.0"
	}
	return m
}

func (p *Proc) call(method string, params any, timeout time.Duration) (json.RawMessage, error) {
	quit := make(chan struct{})
	defer close(quit)
	p.rmu.Lock()
	p.nextID++
	id := p.nextID
	ch := make(chan rpcMsg, 1)
	key := strconv.Itoa(id)
	p.waits[key] = ch
	p.rmu.Unlock()
	defer func() {
		p.rmu.Lock()
		delete(p.waits, key)
		p.rmu.Unlock()
	}()
	if err := p.WriteJSON(p.envelope(map[string]any{"id": id, "method": method, "params": params})); err != nil {
		return nil, err
	}
	select {
	case m := <-ch:
		if m.Error != nil {
			if method == "turn/steer" && len(m.Result) != 0 && string(m.Result) != "null" {
				return nil, fmt.Errorf("%s returned both a result and an error", method)
			}
			return nil, fmt.Errorf("%s: %w", method, m.Error)
		}
		return m.Result, nil
	case <-p.done:
		return nil, fmt.Errorf("%s: %w", method, errExited)
	case <-p.connectedFor(timeout, quit):
		return nil, fmt.Errorf("%s: no answer after %s", method, timeout)
	}
}

func (p *Proc) notify(method string, params any) error {
	return p.WriteJSON(p.envelope(map[string]any{"method": method, "params": params}))
}

func (p *Proc) reply(id json.RawMessage, result any) error {
	return p.WriteJSON(p.envelope(map[string]any{"id": id, "result": result}))
}

func (p *Proc) replyError(id json.RawMessage, msg string) error {
	return p.WriteJSON(p.envelope(map[string]any{"id": id, "error": rpcError{Code: -32601, Message: msg}}))
}

func (p *Proc) unreadable(line []byte, err error) {
	if len(bytes.TrimSpace(line)) > 0 {
		log.Printf("%s: dropped an output line of %d bytes that is not JSON: %v", p.title, len(line), err)
	}
}

func readJSON(what string, raw []byte, v any) bool {
	if len(raw) == 0 {
		return false
	}
	if err := json.Unmarshal(raw, v); err != nil {
		log.Printf("%s: unreadable JSON: %v", what, err)
		return false
	}
	return true
}

func (p *Proc) route(line []byte) (rpcMsg, bool) {
	var m rpcMsg
	if err := json.Unmarshal(line, &m); err != nil {
		p.unreadable(line, err)
		return m, false
	}
	if m.Method == "" && len(m.ID) > 0 {
		key := string(m.ID)
		if s, err := strconv.Unquote(key); err == nil {
			key = s
		}
		p.rmu.Lock()
		ch := p.waits[key]
		delete(p.waits, key)
		p.rmu.Unlock()
		if ch != nil {
			ch <- m
		}
		return m, false
	}
	return m, m.Method != ""
}

func (p *Proc) connectedFor(d time.Duration, quit <-chan struct{}) <-chan time.Time {
	if p.on == "" {
		return time.After(d)
	}
	ch := make(chan time.Time, 1)
	go func() {
		const step = 250 * time.Millisecond
		var spent time.Duration
		t := time.NewTicker(step)
		defer t.Stop()
		for spent < d {
			select {
			case <-p.done:
				return
			case <-quit:
				return
			case <-t.C:
				if p.connected(p.on) {
					spent += step
				}
			}
		}
		ch <- time.Now()
	}()
	return ch
}

func (p *Proc) UnansweredReplies(answered map[string]bool) [][]byte {
	p.dmu.Lock()
	list := p.deferred
	p.deferred = nil
	p.dmu.Unlock()
	var out [][]byte
	for _, b := range list {
		if id := replyID(b); id != "" && !answered[id] {
			out = append(out, b)
		}
	}
	return out
}

func replyID(b []byte) string {
	var m map[string]any
	if json.Unmarshal(b, &m) != nil {
		return ""
	}
	if r, _ := m["response"].(map[string]any); m["type"] == "control_response" {
		id, _ := r["request_id"].(string)
		return id
	}
	if id, ok := m["id"]; ok && m["method"] == nil {
		raw, _ := json.Marshal(id)
		return string(raw)
	}
	return ""
}
