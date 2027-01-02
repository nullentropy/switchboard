package main

import (
	"fmt"
	"testing"
	"time"

	"switchboard/widget"
)

func pinIDs(a *Agent, now time.Time) []string {
	a.mu.Lock()
	defer a.mu.Unlock()
	var ids []string
	for _, e := range a.pins(now) {
		ids = append(ids, e.Widget.ID)
	}
	return ids
}

func showProgress(t *testing.T, a *Agent, id string, pin bool, v float64) {
	t.Helper()
	js := fmt.Sprintf(`{"id":%q,"kind":"progress","pin":%v,"progress":{"bars":[{"label":"a","value":%v}]}}`, id, pin, v)
	if _, err := a.ShowWidget(widgetArgs(t, js)); err != nil {
		t.Fatal(err)
	}
}

func TestPinnedWidgetLifetime(t *testing.T) {
	a, _ := stubAgent(t)
	now := time.Now()
	showProgress(t, a, "build", true, 0.2)
	showProgress(t, a, "plain", false, 0.2)
	showProgress(t, a, "tests", true, 0.5)
	if got := fmt.Sprint(pinIDs(a, now)); got != "[build tests]" {
		t.Fatalf("pinned %s, want [build tests]", got)
	}

	showProgress(t, a, "tests", false, 0.6)
	if got := fmt.Sprint(pinIDs(a, now)); got != "[build]" {
		t.Fatalf("an update without pin left %s pinned", got)
	}

	a.DropPin("build")
	showProgress(t, a, "build", true, 0.4)
	if got := pinIDs(a, now); len(got) != 0 {
		t.Fatalf("a dismissed widget came back on update: %v", got)
	}
	if s := a.Status(); len(s.Meta.PinsDropped) != 1 {
		t.Fatalf("the dismissal is not kept in the session: %v", s.Meta.PinsDropped)
	}

	showProgress(t, a, "deploy", true, 1)
	if got := fmt.Sprint(pinIDs(a, time.Now())); got != "[deploy]" {
		t.Fatalf("finished progress hid at once: %s", got)
	}
	if got := pinIDs(a, time.Now().Add(pinLinger+time.Second)); len(got) != 0 {
		t.Fatalf("finished progress still pinned after %s: %v", pinLinger, got)
	}
	showProgress(t, a, "deploy", true, 1)
	if got := pinIDs(a, time.Now().Add(pinLinger+time.Second)); len(got) != 0 {
		t.Fatalf("updating finished progress restarted its linger: %v", got)
	}
	showProgress(t, a, "deploy", true, 0.9)
	if got := fmt.Sprint(pinIDs(a, time.Now().Add(pinLinger+time.Second))); got != "[deploy]" {
		t.Fatalf("progress that went back under 1 stayed hidden: %s", got)
	}
}

func TestPinsAfterReplay(t *testing.T) {
	a, _ := stubAgent(t)
	a.mu.Lock()
	a.Meta.PinsDropped = []string{"old"}
	for _, js := range []string{
		`{"id":"old","kind":"progress","pin":true,"progress":{"bars":[{"label":"a","value":0.3}]}}`,
		`{"id":"done","kind":"progress","pin":true,"progress":{"bars":[{"label":"a","value":1}]}}`,
		`{"id":"live","kind":"progress","pin":true,"progress":{"bars":[{"label":"a","value":0.3}]}}`,
	} {
		w, err := widget.Parse(widgetArgs(t, js))
		if err != nil {
			t.Fatal(err)
		}
		_, _ = a.putWidget(w, false)
	}
	a.mu.Unlock()
	if got := fmt.Sprint(pinIDs(a, time.Now())); got != "[live]" {
		t.Fatalf("after replay pinned %s, want [live]", got)
	}

	a.mu.Lock()
	a.ClearConversation()
	a.mu.Unlock()
	showProgress(t, a, "old", true, 0.1)
	if got := fmt.Sprint(pinIDs(a, time.Now())); got != "[old]" {
		t.Fatalf("a new widget reusing a dismissed id stayed hidden: %s", got)
	}
}

func TestPinRestore(t *testing.T) {
	a, _ := stubAgent(t)
	showProgress(t, a, "arthur", true, 0.1)
	a.DropPin("arthur")
	restored := newAgent(a.hub, a.meta())
	showProgress(t, restored, "arthur", true, 0.4)
	showProgress(t, restored, "ford", true, 0.2)
	if got := fmt.Sprint(pinIDs(restored, time.Now())); got != "[ford]" {
		t.Fatal(got)
	}
	restored.RestorePin("arthur")
	if got := fmt.Sprint(pinIDs(restored, time.Now())); got != "[arthur ford]" {
		t.Fatal(got)
	}
}

func TestPinProgress(t *testing.T) {
	bars := func(vs ...float64) Entry {
		p := &widget.Progress{}
		for _, v := range vs {
			p.Bars = append(p.Bars, widget.Bar{Value: v})
		}
		return Entry{Widget: &widget.Widget{Kind: "progress", Progress: p}}
	}
	table := Entry{Widget: &widget.Widget{Kind: "table"}}
	if _, ok := pinProgress([]Entry{table}); ok {
		t.Fatal("a table counted as progress")
	}
	if f, ok := pinProgress([]Entry{bars(0, 1), table, bars(0.5, 1.5)}); !ok || f != 0.625 {
		t.Fatalf("got %v %v, want 0.625", f, ok)
	}
}
