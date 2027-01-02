package main

import (
	"reflect"
	"slices"
	"switchboard/driver"
	"testing"
)

type steerDriver struct{ stubDriver }

func (*steerDriver) SteersMidTurn() {}

func steerAgent(t *testing.T, d driver.Driver) *Agent {
	t.Helper()
	a, _ := stubAgent(t)
	a.drv = d
	a.SendFrom("Find the Ultimate Question", "dispatcher")
	if s := a.Snapshot(); s.State != Working {
		t.Fatalf("after the first message the state is %s, want Working", s.State)
	}
	return a
}

func echo(a *Agent) {
	claudeSays(a, map[string]any{"type": "user", "isReplay": true, "message": map[string]any{"role": "user", "content": "x"}})
}

func TestMidTurnMessageRouting(t *testing.T) {
	cases := []struct {
		name   string
		steers bool
		from   string
		setup  func(a *Agent)
		queued bool
	}{
		{name: "claude working", steers: true},
		{name: "codex or gemini working", queued: true},
		{name: "claude permission prompt", steers: true, from: "dispatcher", queued: true, setup: func(a *Agent) {
			a.Pending = []*Pending{{Ask: driver.Ask{ReqID: "r1", Tool: "Bash"}}}
			a.State = NeedsYou
		}},
		{name: "claude question", steers: true, from: "dispatcher", queued: true, setup: func(a *Agent) {
			a.Pending = []*Pending{{Ask: driver.Ask{ReqID: "r1", Questions: []driver.Question{{}}}}}
			a.State = NeedsYou
		}},
		{name: "claude stopping", steers: true, queued: true, setup: func(a *Agent) { a.stopAsked = true }},
		{name: "claude compacting", steers: true, queued: true, setup: func(a *Agent) { a.compacting = true }},
		{name: "claude host away", steers: true, queued: true, setup: func(a *Agent) { a.Meta.Host = "nowhere" }},
		{name: "claude message being edited", steers: true, queued: true, setup: func(a *Agent) {
			a.enqueue("Draft", "")
			a.editing = a.queueID
		}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			var d driver.Driver = &stubDriver{}
			if c.steers {
				d = &steerDriver{}
			}
			a := steerAgent(t, d)
			if c.setup != nil {
				a.mu.Lock()
				c.setup(a)
				a.mu.Unlock()
			}
			if c.from != "dispatcher" {
				a.SendFrom("Bring a towel", c.from)
			} else if held, _, _ := a.queueMessage(Queued{Text: "Bring a towel", From: c.from}, false); !held {
				a.SendFrom("Bring a towel", c.from)
			}
			s := a.Snapshot()
			queued := slices.Contains(queuedTexts(s), "Bring a towel")
			if queued != c.queued {
				t.Fatalf("queued = %v, want %v (queue %q, state %s)", queued, c.queued, queuedTexts(s), s.State)
			}
			if !c.queued {
				if got := userTexts(s); !reflect.DeepEqual(got, []string{"Find the Ultimate Question", "Bring a towel"}) {
					t.Fatalf("transcript %q", got)
				}
				if s.State != Working {
					t.Fatalf("state %s after steering, want Working", s.State)
				}
			}
		})
	}
}

func TestPendingUpdates(t *testing.T) {
	a, _ := stubAgent(t)
	a.drv, a.State = &driver.Codex{}, Working
	for _, q := range []Queued{
		{From: "dispatcher", Text: "Earth", updateKey: "route"},
		{From: "dispatcher", Text: "Ask Ford"},
		{From: "dispatcher", Text: "Magrathea", updateKey: "route"},
		{Text: "Bring a towel"},
		{From: "dispatcher", Text: "Betelgeuse", updateKey: "route"},
	} {
		a.queueMessage(q, false)
	}
	want := []string{"Ask Ford", "Magrathea", "Bring a towel", "Betelgeuse"}
	if got := queuedTexts(a.Snapshot()); !slices.Equal(got, want) {
		t.Fatalf("pending %q, want %q", got, want)
	}
}

func TestMidTurnRoutingTurnTracking(t *testing.T) {
	t.Run("absorbed into the running turn", func(t *testing.T) {
		a := steerAgent(t, &steerDriver{})
		echo(a)
		a.Send("Bring a towel")
		echo(a)
		if by := a.Snapshot().Meta.TurnBy; by != "user and dispatcher" {
			t.Fatalf("turn from %q, want user and dispatcher", by)
		}
		endTurn(a)
		if s := a.Snapshot(); s.State != Done {
			t.Fatalf("state %s after the only result, want Ready", s.State)
		}
	})
	t.Run("local command", func(t *testing.T) {
		a := steerAgent(t, &steerDriver{})
		endTurn(a)
		if s := a.Snapshot(); s.State != Done {
			t.Fatalf("state %s after a result with no echo, want Ready", s.State)
		}
		a.Send("Bring a towel")
		echo(a)
		endTurn(a)
		if s := a.Snapshot(); s.State != Done {
			t.Fatalf("state %s after the next turn, want Ready", s.State)
		}
	})
	t.Run("read after the turn ends starts the next turn", func(t *testing.T) {
		a := steerAgent(t, &steerDriver{})
		echo(a)
		a.Send("Bring a towel")
		endTurn(a)
		s := a.Snapshot()
		if s.State != Working || s.Meta.TurnBy != "user" {
			t.Fatalf("after the first result: state %s, turn from %q; want Working from user", s.State, s.Meta.TurnBy)
		}
		echo(a)
		endTurn(a)
		if s := a.Snapshot(); s.State != Done || len(s.Queued) != 0 {
			t.Fatalf("after the second result: state %s, queued %q; want Ready and empty", s.State, queuedTexts(s))
		}
	})
}
