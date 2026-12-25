package main

import (
	"context"
	"net"
	"slices"
	"strings"
	"switchboard/host"
	"switchboard/hostd"
	"time"
)

const wakeTick = 5 * time.Second

type wakeWatch struct {
	last  time.Time
	addrs []string
	known bool
}

func (w *wakeWatch) step(now time.Time, remote bool, read func() []string) bool {
	woke := slept(w.last, now, wakeTick)
	w.last = now
	if !remote {
		w.known = false
		return false
	}
	cur := read()
	moved := w.known && !slices.Equal(cur, w.addrs)
	w.addrs, w.known = cur, true
	return woke || moved
}

func (h *Hub) watchWake() {
	w := wakeWatch{last: time.Now()}
	for range time.Tick(wakeTick) {
		if w.step(time.Now(), hosts.remote(), localAddrs) {
			h.reconnectAll()
		}
	}
}

func localAddrs() []string {
	list, err := net.InterfaceAddrs()
	if err != nil {
		return nil
	}
	var out []string
	for _, a := range list {
		if s := a.String(); !strings.HasPrefix(s, "127.") && !strings.HasPrefix(s, "::1") && !strings.HasPrefix(s, "fe80:") {
			out = append(out, s)
		}
	}
	slices.Sort(out)
	return out
}

func (h *Hub) reconnectAll() {
	for _, hh := range hosts.all() {
		switch x := hh.(type) {
		case *hostd.Host:
			go func() {
				if x.State() != host.Connected {
					x.Reconnect()
					return
				}
				ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
				defer cancel()
				if x.Ping(ctx) != nil {
					x.Refresh()
				}
			}()
		case interface{ Reconnect() }:
			go x.Reconnect()
		}
	}
}

func slept(last, now time.Time, tick time.Duration) bool {
	return now.Round(0).Sub(last.Round(0)) > 6*tick
}
