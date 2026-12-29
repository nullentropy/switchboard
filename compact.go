package main

import (
	"os"
	"time"

	"switchboard/driver"
)

const (
	idleCompactAfter      = 50 * time.Minute
	idleCompactMinContext = 50_000
	idleCompactTick       = 30 * time.Second
	cacheTTL              = time.Hour
	compactDeadline       = cacheTTL - 5*time.Minute
)

var compactAfter = idleCompactAfter

func idleCompactDue(idle time.Duration, ctx int, workersBusy, compacted bool) bool {
	return !compacted && !workersBusy && ctx > idleCompactMinContext &&
		idle >= compactAfter && idle < compactDeadline
}

func setCompactAfter() {
	if d, err := time.ParseDuration(os.Getenv("SWITCHBOARD_IDLE_COMPACT_AFTER")); err == nil && d > 0 {
		compactAfter = d
	}
}

func (h *Hub) watchIdle() {
	for range time.Tick(idleCompactTick) {
		h.compactIdleDispatcher()
	}
}

func (h *Hub) workersBusy() bool {
	for _, a := range h.Agents() {
		a.mu.Lock()
		busy := a.Meta.Parent == "dispatcher" && (a.busy() || a.State == Background)
		a.mu.Unlock()
		if busy {
			return true
		}
	}
	return false
}

func (h *Hub) compactIdleDispatcher() {
	busy := h.workersBusy()
	d := h.Dispatcher
	d.mu.Lock()
	ok := providerOf(d.Meta) == "claude" && d.State == Done && d.p != nil && !d.idleFrom.IsZero() && d.editing == 0 && len(d.queue) == 0 &&
		idleCompactDue(clock().Sub(d.idleFrom), d.ctxUsed, busy, d.idleCompacted)
	if !ok {
		d.mu.Unlock()
		return
	}
	d.compacting, d.idleCompacted = true, true
	d.State = Working
	d.Activity = driver.Compacting
	d.station = "Think"
	d.TurnFrom = time.Now()
	d.mu.Unlock()
	d.changed()
	if err := d.drv.Send(d, "/compact", nil); err != nil {
		d.fail(err)
	}
}
