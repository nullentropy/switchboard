package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"switchboard/driver"
	"switchboard/host"
	"switchboard/hostd"
)

func (h *Hub) keepsRunning(m Meta) bool {
	if m.Host == "" || m.HostProc == "" {
		return false
	}
	c, ok := h.Settings().host(m.Host)
	return !ok || !c.StopOnQuit
}

func (h *Hub) detachKept(kept map[string]bool) {
	for on := range kept {
		if hh, ok := hosts.get(on).(*hostd.Host); ok {
			hh.Detach()
		}
	}
}

func gapNote(a *Agent) {
	a.Event(func() bool {
		a.addEntry(Entry{Kind: EntryNote, Text: "Earlier output is not available."})
		return true
	})
}

func lineFunc(a *Agent, p *driver.Proc) func([]byte) {
	read := driver.Lines(a.drv, a, p)
	if read == nil {
		return nil
	}
	return func(line []byte) {
		if line == nil {
			gapNote(a)
			return
		}
		read(line)
	}
}

type adoption struct {
	h    *Hub
	a    *Agent
	m    Meta
	hh   *hostd.Host
	proc string
}

func (h *Hub) adopt(a *Agent) {
	m := a.meta()
	hh, ok := hosts.get(m.Host).(*hostd.Host)
	build, procID := hostd.SplitRef(m.HostProc)
	ad := &adoption{h: h, a: a, m: m, hh: hh, proc: procID}
	if !ok {
		if err := h.endWithoutHelper(m.Host, m.HostProc); err != nil {
			if ad.again(err) {
				return
			}
			log.Printf("adopt %s on %s: could not end it under the helper: %v", m.Title, m.Host, err)
		}
		ad.gone("the host has no helper", false)
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Minute)
	defer cancel()
	if build != "" && build != hh.DaemonBuild() {
		old, err := h.oldHelper(ctx, hh, build)
		if err != nil {
			if !ad.again(err) {
				ad.gone("the helper build that ran it is gone: "+err.Error(), false)
			}
			return
		}
		ad.hh = old
	}
	if ad.dropped(ctx) {
		return
	}
	if info, lines, ok := ad.record(ctx); ok {
		ad.attach(ctx, info, lines)
	}
}

func (ad *adoption) gone(why string, end bool) {
	a, h, m, hh := ad.a, ad.h, ad.m, ad.hh
	log.Printf("adopt %s on %s: %s", m.Title, m.Host, why)
	if end && hh != nil {
		ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
		if err := hh.Forget(ctx, ad.proc); err != nil {
			log.Printf("end %s on %s: %v", m.Title, m.Host, err)
		}
		cancel()
	}
	if hh != nil {
		h.closeOldHelper(hh)
	}
	a.mu.Lock()
	a.Meta.HostProc = ""
	a.mu.Unlock()
	h.lateHistory(a)
	a.mu.Lock()
	a.State, a.Activity = Interrupted, ""
	if a.Meta.Last != "background" {
		a.Meta.Last = "interrupted"
	}
	a.mu.Unlock()
	a.changed()
	h.noteInterrupted(a)
	go h.save()
	go a.flushQueued()
}

func (ad *adoption) again(err error) bool {
	if !errors.Is(err, host.ErrOffline) && !errors.Is(err, context.DeadlineExceeded) {
		return false
	}
	log.Printf("adopt %s on %s: %v; trying again", ad.m.Title, ad.m.Host, err)
	ad.h.retryOnHost(ad.m.Host, func() { ad.h.adopt(ad.a) })
	return true
}

func (ad *adoption) dropped(ctx context.Context) bool {
	a, h := ad.a, ad.h
	a.mu.Lock()
	stopped := a.stopped
	a.mu.Unlock()
	if !stopped && slices.Contains(h.Agents(), a) {
		return false
	}
	if err := ad.hh.Forget(ctx, ad.proc); err != nil {
		log.Printf("end %s on %s: %v", ad.m.Title, ad.m.Host, err)
	}
	a.mu.Lock()
	a.Meta.HostProc = ""
	a.mu.Unlock()
	go h.save()
	go a.flushQueued()
	h.closeOldHelper(ad.hh)
	return true
}

func (ad *adoption) record(ctx context.Context) (hostd.ProcInfo, []hostd.LogLine, bool) {
	procs, err := ad.hh.Procs(ctx)
	if err != nil {
		if !ad.again(err) {
			ad.gone(err.Error(), true)
		}
		return hostd.ProcInfo{}, nil, false
	}
	i := slices.IndexFunc(procs, func(p hostd.ProcInfo) bool { return p.Proc == ad.proc })
	if i < 0 {
		ad.gone("the helper does not have the process", false)
		return hostd.ProcInfo{}, nil, false
	}
	lines, err := ad.hh.Log(ctx, procs[i].Proc)
	if err != nil {
		if !ad.again(err) {
			ad.gone(err.Error(), true)
		}
		return hostd.ProcInfo{}, nil, false
	}
	return procs[i], lines, true
}

func (ad *adoption) attach(ctx context.Context, info hostd.ProcInfo, lines []hostd.LogLine) {
	a, h, m, hh := ad.a, ad.h, ad.m, ad.hh
	var last uint64
	for _, l := range lines {
		last = max(last, l.Seq)
	}
	answered, nextID := adoptAnswers(lines)
	p := driver.NewProc(a, m.Host, m.Title, nextID)
	p.Mute(true)
	read := lineFunc(a, p)
	if read == nil {
		ad.gone("the session's agent cannot be adopted", true)
		return
	}
	if d, ok := a.drv.(*driver.Gemini); ok {
		lost := 0
		if logGaps(lines).missed > 0 {
			lost = nextID
		}
		read = d.AdoptLines(a, lines, read, lost)
	}
	feed := &heldLines{read: read}
	hp, _, err := hh.Adopt(ctx, info.Proc, last, p.Attach, feed.line)
	if err != nil {
		if !ad.again(err) {
			ad.gone(err.Error(), true)
		}
		return
	}
	h.keepToken(a, info.Note)
	a.NoteMemoryTool(len(info.Note) == 32 && h.mcpServer() != nil)
	if port := h.mcpPort(); port != 0 {
		if _, err := hh.Relay(ctx, port); err != nil {
			log.Printf("tool server for %s on %s: %v", m.Title, m.Host, err)
		}
	}
	ad.replayHistory(info, lines)
	open := driver.OpenTurn(a.drv, lines)
	ad.replayLog(lines, read)
	p.Mute(false)
	ended, ok := a.finishAdopt(p, open, answered)
	a.mu.Lock()
	deny := slices.DeleteFunc(a.replayDeny, func(q *Pending) bool { return answered[q.ReqID] })
	a.replayDeny = nil
	a.mu.Unlock()
	if !ok {
		if err := hh.Forget(ctx, info.Proc); err != nil {
			log.Printf("end %s on %s: %v", m.Title, m.Host, err)
		}
		h.closeOldHelper(hh)
		a.changed()
		go h.save()
		return
	}
	feed.goLive()
	for _, b := range p.UnansweredReplies(answered) {
		_ = hp.Write(append(b, '\n'))
	}
	for _, q := range deny {
		go a.drv.Answer(a, &q.Ask, false, false, nil, readOnlyRefusal)
	}
	go ad.watch(p, hp)
	a.changed()
	ad.announce(ended)
}

type heldLines struct {
	mu   sync.Mutex
	held [][]byte
	live bool
	read func([]byte)
}

func (f *heldLines) line(line []byte) {
	f.mu.Lock()
	if !f.live {
		f.held = append(f.held, append([]byte(nil), line...))
		f.mu.Unlock()
		return
	}
	f.mu.Unlock()
	f.read(line)
}

func (f *heldLines) goLive() {
	f.mu.Lock()
	for len(f.held) > 0 {
		line := f.held[0]
		f.held = f.held[1:]
		f.mu.Unlock()
		f.read(line)
		f.mu.Lock()
	}
	f.live = true
	f.mu.Unlock()
}

func (ad *adoption) replayHistory(info hostd.ProcInfo, lines []hostd.LogLine) {
	a := ad.a
	if _, ok := a.drv.(driver.Claude); ok {
		if lines, err := claudeHistory(ad.h, ad.m, info.Started); err == nil {
			a.Event(func() bool {
				a.Replay(lines)
				return true
			})
		}
	}
	if d, ok := a.drv.(*driver.Codex); ok {
		a.Event(func() bool {
			d.ReplayThread(a, lines)
			return true
		})
	}
}

func (ad *adoption) replayLog(lines []hostd.LogLine, read func([]byte)) {
	a := ad.a
	a.mu.Lock()
	a.replaying, a.replayEnded, a.liveReplay = true, false, true
	a.State, a.Activity = Done, ""
	a.mu.Unlock()
	var prev uint64
	for _, l := range lines {
		if l.Seq > prev+1 {
			gapNote(a)
		}
		prev = l.Seq
		if !l.In {
			read(l.Data)
			continue
		}
		if text, imgs, ok := driver.Sent(a.drv, l.Data); ok {
			a.Event(func() bool {
				if text = a.ReplayWidgetReplies(text); (text == "" || strings.HasPrefix(text, "<")) && len(imgs) == 0 {
					return false
				}
				a.AddUser(text, imgs)
				return true
			})
		}
	}
}

func (ad *adoption) watch(p *driver.Proc, hp host.Proc) {
	ad.a.Exited(p, p.Wait(hp))
	ad.h.closeOldHelper(ad.hh)
}

func (ad *adoption) announce(ended bool) {
	a, h := ad.a, ad.h
	a.mu.Lock()
	atQuit := a.lastAtQuit
	a.mu.Unlock()
	midTurn := atQuit == "interrupted" || atQuit == "background"
	switch {
	case len(a.Status().Pending) > 0:
		if midTurn {
			h.alert(a)
		}
	case ended:
		if s := a.Status(); midTurn && s.State == Background {
			go h.report(a, "finished its turn, "+strings.ToLower(waitingOn(s.Subs)))
		} else if midTurn {
			go h.done(a)
		}
		go a.flushQueued()
	default:
		go a.flushQueued()
	}
}

type gaps struct {
	missed int
	end    uint64
}

func logGaps(lines []hostd.LogLine) gaps {
	var g gaps
	var prev uint64
	for _, l := range lines {
		if l.Seq > prev+1 {
			g.missed += int(l.Seq - prev - 1)
			g.end = l.Seq
		}
		prev = l.Seq
	}
	return g
}

func adoptAnswers(lines []hostd.LogLine) (map[string]bool, int) {
	g := logGaps(lines)
	answered, nextID := map[string]bool{}, 0
	for _, l := range lines {
		var msg map[string]any
		if json.Unmarshal(l.Data, &msg) != nil {
			continue
		}
		if !l.In {
			if l.Seq < g.end {
				if id := requestID(msg); id != "" {
					answered[id] = true
				}
			}
			continue
		}
		if r, _ := msg["response"].(map[string]any); msg["type"] == "control_response" {
			if id, _ := r["request_id"].(string); id != "" {
				answered[id] = true
			}
		}
		if id, ok := msg["id"]; ok {
			raw, _ := json.Marshal(id)
			if msg["method"] == nil {
				answered[string(raw)] = true
			} else if n, err := strconv.Atoi(strings.Trim(string(raw), `"`)); err == nil && n > nextID {
				nextID = n
			}
		}
	}
	return answered, nextID + g.missed
}

func requestID(msg map[string]any) string {
	if msg["type"] == "control_request" {
		id, _ := msg["request_id"].(string)
		return id
	}
	if id, ok := msg["id"]; ok && msg["method"] != nil {
		raw, _ := json.Marshal(id)
		return string(raw)
	}
	return ""
}

func (h *Hub) oldHelper(ctx context.Context, cur *hostd.Host, build string) (*hostd.Host, error) {
	key := cur.Name() + "\x00" + build
	h.mu.Lock()
	if h.remote.oldHelpers == nil {
		h.remote.oldHelpers = map[string]*hostd.Host{}
		h.remote.oldDials = map[string]*sync.Mutex{}
	}
	dial := h.remote.oldDials[key]
	if dial == nil {
		dial = &sync.Mutex{}
		h.remote.oldDials[key] = dial
	}
	h.mu.Unlock()
	dial.Lock()
	defer dial.Unlock()
	h.mu.Lock()
	if old := h.remote.oldHelpers[key]; old != nil {
		h.mu.Unlock()
		return old, nil
	}
	h.mu.Unlock()
	old, err := dialOldHelper(ctx, cur, build)
	if err != nil {
		return nil, err
	}
	h.mu.Lock()
	h.remote.oldHelpers[key] = old
	h.mu.Unlock()
	return old, nil
}

var dialOldHelper = func(ctx context.Context, cur *hostd.Host, build string) (*hostd.Host, error) {
	return dialHelper(ctx, cur.Base, cur.Name(), build)
}

func dialHelper(ctx context.Context, b host.Host, name, build string) (*hostd.Host, error) {
	base, ok := b.(interface{ Command(string) []string })
	if !ok {
		return nil, errString("the host cannot run an older helper")
	}
	info, err := b.Info(ctx)
	if err != nil {
		return nil, err
	}
	dir := info.Data + "/switchboard/hostd/" + build
	exe := dir + "/switchboard-hostd"
	if _, err := b.Stat(ctx, exe); err != nil {
		return nil, err
	}
	dial := func(ctx context.Context) (io.ReadWriteCloser, error) {
		return startPipe(base.Command("exec " + host.Quote(exe) + " connect " + host.Quote(dir)))
	}
	old := hostd.NewHost(name, &noClose{b}, build, dial)
	old.Begin()
	if err := waitConnected(ctx, old); err != nil {
		old.Close()
		return nil, err
	}
	return old, nil
}

func (h *Hub) closeOldHelper(hh *hostd.Host) {
	h.mu.Lock()
	for k, old := range h.remote.oldHelpers {
		if old == hh && hh.ProcCount() == 0 {
			delete(h.remote.oldHelpers, k)
			h.mu.Unlock()
			hh.Close()
			return
		}
	}
	h.mu.Unlock()
}

type noClose struct{ host.Host }

func (noClose) Close() {}

func (a *Agent) finishAdopt(p *driver.Proc, open bool, answered map[string]bool) (ended, ok bool) {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.replaying, a.liveReplay = false, false
	ended = a.replayEnded && !open
	a.replayEnded = false
	if a.stopAsked {
		a.State, a.Activity, a.Pending = Ended, "", nil
		a.Meta.HostProc = ""
		return false, false
	}
	if open && a.State != NeedsYou {
		a.State, a.Activity = Working, "Thinking"
	}
	a.p, a.stopped = p, false
	a.Pending = slices.DeleteFunc(a.Pending, func(q *Pending) bool { return answered[q.ReqID] })
	if len(a.Pending) == 0 && a.State == NeedsYou {
		a.State, a.Activity = Working, "Thinking"
	}
	return ended, true
}

func (h *Hub) endWithoutHelper(on, ref string) error {
	build, id := hostd.SplitRef(ref)
	if build == "" {
		return errNoHelper
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	hh, err := dialHelper(ctx, hosts.get(on), on, build)
	if err != nil {
		if errors.Is(err, host.ErrOffline) || errors.Is(err, context.DeadlineExceeded) {
			return err
		}
		return fmt.Errorf("%w: %v", errNoHelper, err)
	}
	defer hh.Close()
	if err := hh.Forget(ctx, id); err != nil && !errors.Is(err, hostd.ErrGone) {
		return err
	}
	return nil
}
