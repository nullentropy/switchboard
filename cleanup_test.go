package main

import (
	"slices"
	"testing"
)

func TestCleanUpOffersOnlyGoalsThatAreFinishedWithNothingLeftAndLooseFinishedSessions(t *testing.T) {
	p := planCleanup([]cleanSession{
		{title: "a", goal: "Ship SSO", finished: true},
		{title: "b", goal: "Ship SSO", finished: true},
		{title: "c", goal: "Billing", finished: true},
		{title: "d", goal: "Billing", finished: false},
		{title: "e", goal: "Docs", finished: true, open: "2 uncommitted files"},
		{title: "f", finished: true},
		{title: "g", finished: false},
	})
	if !slices.Equal(p.goals, []string{"Ship SSO"}) || len(p.sessions) != 1 || p.sessions[0].title != "f" || len(p.held) != 1 {
		t.Fatalf("plan = %+v", p)
	}
	if planCleanup([]cleanSession{{title: "x", goal: "G", finished: true, open: "1 unpushed commit"}, {title: "y", finished: false}}).any() {
		t.Fatal("a goal with unpushed work and a working session offered a clean up")
	}
}
