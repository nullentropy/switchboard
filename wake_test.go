package main

import (
	"testing"
	"time"
)

func TestSleepMeasuredOnWallClock(t *testing.T) {
	before := time.Now()
	after := before.Add(5 * time.Second).Round(0).Add(10 * time.Minute)
	if !slept(before, after, 5*time.Second) {
		t.Fatal("a ten minute gap on the wall clock was not a sleep")
	}
	if slept(before, before.Add(5*time.Second), 5*time.Second) {
		t.Fatal("one tick read as a sleep")
	}
}

func TestWakeWatch(t *testing.T) {
	now := time.Date(2026, 5, 25, 9, 0, 0, 0, time.UTC)
	reads := 0
	addrs := []string{"10.0.0.42/24"}
	read := func() []string { reads++; return addrs }
	w := wakeWatch{last: now}
	tick := func(remote bool) bool {
		now = now.Add(wakeTick)
		return w.step(now, remote, read)
	}
	if tick(false) || reads != 0 {
		t.Fatalf("with no remote host: %d address reads, want none and no reconnect", reads)
	}
	for range 2 {
		if tick(true) {
			t.Fatal("reconnected though the addresses did not change")
		}
	}
	addrs = []string{"192.168.4.2/24"}
	if !tick(true) {
		t.Fatal("no reconnect after the network changed")
	}
	addrs = nil
	if !tick(true) {
		t.Fatal("no reconnect after the network went away")
	}
	now = now.Add(10 * time.Minute)
	if !tick(true) {
		t.Fatal("no reconnect after a sleep")
	}
}
