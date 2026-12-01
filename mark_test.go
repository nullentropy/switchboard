package main

import (
	"net"
	"net/url"
	"testing"
	"time"

	"github.com/gorilla/websocket"
	caution "github.com/nullentropy/caution"
	"github.com/nullentropy/caution/terminal/gfx"
	"github.com/nullentropy/caution/terminal/gpu/gputest"
	"github.com/nullentropy/caution/terminal/proto"
	"github.com/nullentropy/caution/terminal/render"
	"github.com/nullentropy/caution/terminal/text"
	"github.com/nullentropy/caution/terminal/ui"
)

type fakeLater struct{ due []func() }

func (f *fakeLater) after(_ time.Duration, fn func()) { f.due = append(f.due, fn) }

func (f *fakeLater) run() {
	due := f.due
	f.due = nil
	for _, fn := range due {
		fn()
	}
}

func markClock(t *testing.T) func(time.Duration) {
	t.Helper()
	now := time.Date(2026, 11, 28, 12, 0, 0, 0, time.UTC)
	reduce := reduceMotion
	clock = func() time.Time { return now }
	reduceMotion = func() bool { return false }
	t.Cleanup(func() { clock, reduceMotion = time.Now, reduce })
	return func(d time.Duration) { now = now.Add(d) }
}

func prog(m *stateMark) float64 { return m.orbit.Prop("uniforms").(map[string]float64)["prog"] }

func TestAMarkThatFinishesWorkingLandsOnItsGlyphOnce(t *testing.T) {
	tick := markClock(t)
	set := Settings{Theme: "Gruvbox"}
	later := &fakeLater{}
	m := newMark(set, later.after, icLoader, 18, "$stWork")
	m.set(set, icCheck, "$stReady")
	if m.orbit == nil || m.glyph.Prop("color") != noInk || len(later.due) != 1 {
		t.Fatalf("finishing swapped at once: orbit %v glyph color %q", m.orbit, m.glyph.Prop("color"))
	}
	r, g, b := tokenRGB(set, "stReady")
	if u := m.orbit.Prop("uniforms").(map[string]float64); u["kind"] != 0 || u["toR"] != r || u["toG"] != g || u["toB"] != b {
		t.Fatalf("landing uniforms %v", u)
	}
	tick(landFor / 2)
	m.set(set, icCheck, "$stReady")
	later.run()
	if p := prog(m); p < 0.49 || p > 0.51 || len(later.due) != 1 {
		t.Fatalf("halfway the landing is at %v with %d steps due", p, len(later.due))
	}
	tick(landFor)
	later.run()
	if m.orbit != nil || m.glyph.Prop("text") != icCheck || m.glyph.Prop("color") != "$stReady" || len(later.due) != 0 {
		t.Fatalf("after landing: orbit %v glyph %q, %d steps due", m.orbit, m.glyph.Prop("text"), len(later.due))
	}
	m.set(set, icCheck, "$stReady")
	if m.orbit != nil || len(later.due) != 0 {
		t.Fatalf("a later update replays the landing")
	}
}

func TestAMarkThatStartsDoneDoesNotLand(t *testing.T) {
	markClock(t)
	set := Settings{}
	later := &fakeLater{}
	for _, m := range []*stateMark{newMark(set, later.after, icCheck, 18, "$stReady"), newMark(set, later.after, "", 18, "$stWork")} {
		m.set(set, icCheck, "$stReady")
		if m.orbit != nil || m.glyph.Prop("text") != icCheck || len(later.due) != 0 {
			t.Fatalf("a mark first shown done played a landing")
		}
	}
}

func TestATileBuiltForAFinishedSessionShowsItsCheckAtOnce(t *testing.T) {
	markClock(t)
	tl := newTile(&View{}, &Agent{})
	later := &fakeLater{}
	tl.icon.after, tl.miniIcon.after = later.after, later.after
	tl.update(Snapshot{State: Ready, Meta: Meta{Title: "marvin"}})
	if tl.icon.orbit != nil || tl.icon.glyph.Prop("text") != icCheck || len(later.due) != 0 {
		t.Fatalf("a tile built done played a landing")
	}
	tl.update(Snapshot{State: Working, Meta: Meta{Title: "marvin"}})
	tl.update(Snapshot{State: Ready, Meta: Meta{Title: "marvin"}})
	if !tl.icon.landing() || !tl.miniIcon.landing() {
		t.Fatalf("a tile that finished does not land")
	}
}

func TestReducedMotionSwapsAtOnce(t *testing.T) {
	markClock(t)
	reduceMotion = func() bool { return true }
	later := &fakeLater{}
	m := newMark(Settings{}, later.after, icLoader, 18, "$stWork")
	m.set(Settings{}, icCheck, "$stReady")
	if m.orbit != nil || m.glyph.Prop("text") != icCheck || len(later.due) != 0 {
		t.Fatalf("reduced motion still lands")
	}
}

func TestWorkingAgainMidLandingSpinsAgain(t *testing.T) {
	tick := markClock(t)
	later := &fakeLater{}
	m := newMark(Settings{}, later.after, icLoader, 18, "$stWork")
	m.set(Settings{}, icCheck, "$stReady")
	tick(landFor / 3)
	later.run()
	m.set(Settings{}, icLoader, "$stWork")
	tick(landFor)
	later.run()
	if m.orbit == nil || m.landing() || prog(m) != 0 || m.glyph.Prop("color") != noInk {
		t.Fatalf("back to working mid-landing: orbit %v landing %v", m.orbit, m.landing())
	}
}

func TestFailedAndNeedsYouLandButOtherStatesSwap(t *testing.T) {
	tick := markClock(t)
	for glyph, kind := range landKind {
		later := &fakeLater{}
		m := newMark(Settings{}, later.after, icLoader, 18, "$stWork")
		m.set(Settings{}, glyph, "$stFail")
		if !m.landing() || m.orbit.Prop("uniforms").(map[string]float64)["kind"] != kind {
			t.Fatalf("%q does not land as kind %v", glyph, kind)
		}
		tick(landFor * 3 / 4)
		later.run()
		if shown := m.glyph.Prop("text") == glyph; shown != (glyph == icHand) {
			t.Fatalf("%q three quarters in: glyph shown %v", glyph, shown)
		}
	}
	later := &fakeLater{}
	m := newMark(Settings{}, later.after, icLoader, 18, "$stWork")
	m.set(Settings{}, icRetry, "$stInt")
	if m.landing() || m.orbit != nil {
		t.Fatalf("interrupted lands")
	}
}

