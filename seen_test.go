package main

import (
	"testing"
	"time"
)

func TestNewSince(t *testing.T) {
	t0 := time.Date(2026, 12, 9, 10, 0, 0, 0, time.UTC)
	at := func(m int) time.Time { return t0.Add(time.Duration(m) * time.Minute) }
	es := []Entry{
		{Kind: EntryUser, Text: "hi", At: at(0)},
		{Kind: EntryAssistant, Text: "hello", At: at(1)},
		{Kind: EntryUser, Text: "more", At: at(5)},
		{Kind: EntryTool, Tool: "Bash", At: at(6)},
		{Kind: EntryNote, Text: "note", At: at(6)},
		{Kind: EntryUser, Text: "[switchboard] done", From: "switchboard", At: at(7)},
		{Kind: EntryAssistant, Text: "ok", At: at(8)},
		{Kind: EntryAssistant, Text: "old replay"},
	}
	for _, c := range []struct {
		seen time.Time
		want int
	}{
		{time.Time{}, -1},
		{at(0), 1},
		{at(1), 5},
		{at(7), 6},
		{at(8), -1},
	} {
		if got := newSince(es, c.seen); got != c.want {
			t.Errorf("newSince(%v) = %d, want %d", c.seen.Sub(t0), got, c.want)
		}
	}
}

func TestTipDue(t *testing.T) {
	loc := time.FixedZone("Magrathea", -7*3600)
	now := time.Date(2026, 5, 25, 15, 30, 20, 0, loc)
	ages := []time.Duration{-90 * time.Second, 0, 20 * time.Second, 59 * time.Second, time.Minute, 30*time.Minute + 5*time.Second,
		59*time.Minute + 59*time.Second, time.Hour, 90 * time.Minute, 2 * time.Hour, 15*time.Hour + time.Minute, 16 * time.Hour,
		40 * time.Hour, 400 * 24 * time.Hour}
	for _, age := range ages {
		at := now.Add(-age)
		due, label := tipDue(at, now), sentLabel(at, now)
		if !due.After(now) {
			t.Fatalf("age %s: the next change is %s away, want it ahead", age, due.Sub(now))
		}
		step := max(due.Sub(now)/200, time.Second)
		for when := now; when.Before(due); when = when.Add(step) {
			if got := sentLabel(at, when); got != label {
				t.Fatalf("age %s: label became %q %s before it was due", age, got, due.Sub(when))
			}
		}
		if got := sentLabel(at, due.Add(-time.Nanosecond)); got != label {
			t.Fatalf("age %s: label became %q just before it was due", age, got)
		}
		if age < 15*time.Hour+30*time.Minute && sentLabel(at, due) == label {
			t.Fatalf("age %s: label is still %q when due", age, label)
		}
	}
}
