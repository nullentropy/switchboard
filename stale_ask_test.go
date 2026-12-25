package main

import (
	"switchboard/driver"
	"testing"
)

func TestStaleAsk(t *testing.T) {
	h := testHub(t, nil, "")
	towel := []driver.Question{{Question: "Bring a towel?", Options: []driver.Option{{Label: "Yes"}, {Label: "No"}}}}
	marvin := newAgent(h, Meta{ID: "marvin", Title: "Paranoid Android"})
	asked := &Pending{Ask: driver.Ask{ReqID: "m1", Questions: towel}, decide: func(bool) {}}
	marvin.Pending = []*Pending{asked}
	marvin.State = NeedsYou
	h.mu.Lock()
	h.agents = append(h.agents, marvin)
	h.mu.Unlock()

	var dismissed []bool
	ask := func(id, q string) *Pending {
		p := &Pending{Ask: driver.Ask{ReqID: id, Questions: []driver.Question{{Question: q}}}, decide: func(allow bool) { dismissed = append(dismissed, allow) }}
		h.Dispatcher.Pending = append(h.Dispatcher.Pending, p)
		h.linkDispatcherAsk(p)
		return p
	}
	ask("d1", "The paranoid android asks: bring a towel? It recommends yes.")
	ask("d2", "Bring a towel?")
	ask("d3", "Which pub should Arthur meet Ford at?")

	marvin.Answer("m1", true, false, map[string]string{"Bring a towel?": "Yes"})

	if left := h.Dispatcher.Pending; len(left) != 1 || left[0].ReqID != "d3" || len(dismissed) != 2 || dismissed[0] {
		t.Fatalf("left %v dismissed %v", left, dismissed)
	}
}
