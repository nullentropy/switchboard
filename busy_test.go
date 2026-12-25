package main

import (
	"testing"
	"time"

	"switchboard/platform"
)

func TestSpritePickHoldsPerTurn(t *testing.T) {
	reduceMotion = func() bool { return false }
	defer func() { reduceMotion = platform.ReduceMotion }()
	h, a := &Hub{}, &Agent{}
	turn := time.Now()
	prev := h.pickSprite(a, turn, Settings{})
	if again := h.pickSprite(a, turn, Settings{}); again != prev {
		t.Fatalf("same turn picked %s then %s", prev.name, again.name)
	}
	for n := 1; n <= 200; n++ {
		p := h.pickSprite(a, turn.Add(time.Duration(n)*time.Second), Settings{})
		if p.name == prev.name {
			t.Fatalf("turn %d repeated sprite %s", n, p.name)
		}
		prev = p
	}
}
