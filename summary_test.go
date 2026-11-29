package main

import (
	"slices"
	"strings"
	"testing"

	caution "github.com/nullentropy/caution"
)

func TestThePRSummaryHasTheGoalPromptsFilesNotesAndCost(t *testing.T) {
	s := Snapshot{
		Meta: Meta{Title: "Fix the Improbability Drive", Goal: "Steal the Heart of Gold", Brief: "Make the drive improbable again"},
		Entries: []Entry{
			{Kind: EntryUser, Text: "Make the drive improbable again"},
			{Kind: EntryAssistant, Text: "Done, it now turns missiles into whales."},
			{Kind: EntryUser, Text: "Also fix the cup of tea"},
		},
		Cost: 3.5,
	}
	s.Meta.Notes = []Note{{Path: "drive/improbable.go", Start: 42, Lines: []string{"x"}, Text: "Seeded from a strong Brownian motion producer"}}
	w := sessionWork{Files: []fileWork{{"drive/improbable.go", "committed"}, {"tea.go", "uncommitted"}}}
	got := prSummary(s, w)
	for _, want := range []string{
		"Fix the Improbability Drive", "Steal the Heart of Gold",
		"Make the drive improbable again", "Also fix the cup of tea",
		"`drive/improbable.go` (committed)", "`tea.go` (uncommitted)",
		"drive/improbable.go:42", "Brownian motion",
		"$3.50",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("summary is missing %q:\n%s", want, got)
		}
	}
	if strings.Contains(got, "missiles into whales") {
		t.Errorf("the summary includes the agent's replies:\n%s", got)
	}

	s.CostUnknown, s.Meta.Provider = true, "codex"
	if got := prSummary(s, w); !strings.Contains(got, "Codex does not report cost") {
		t.Errorf("unknown cost reads:\n%s", got)
	}
}

func TestTheDispatcherCanFetchASessionsPRSummary(t *testing.T) {
	h := newHub(nil, "")
	wallSession(t, h, Meta{Title: "Zaphod", Cwd: t.TempDir(), Goal: "Steal the Heart of Gold", Cost: costOf(1)})
	out, err := (&mcpServer{hub: h}).call("session_summary", map[string]any{"session": "Zaphod"})
	if err != nil || !strings.Contains(out, "Steal the Heart of Gold") {
		t.Fatalf("session_summary: %q %v", out, err)
	}
}

func TestTheSessionMenuCopiesThePRSummary(t *testing.T) {
	h := newHub(nil, "")
	a := wallSession(t, h, Meta{Title: "Zaphod", Cwd: t.TempDir()})
	v := &View{hub: h}
	titles := []string{}
	for _, it := range v.sessionMenu(a) {
		titles = append(titles, it.Title)
	}
	if !slices.Contains(titles, "Copy PR summary") {
		t.Fatalf("session menu %q", titles)
	}
}

func TestATileShowsTheDispatchersFullPromptAndTheGoalViewListsThem(t *testing.T) {
	brief := "Find out why the mice want the Question. " + strings.Repeat("Ask Deep Thought politely and wait seven and a half million years. ", 4)
	r := newOpenRig(t, 1, 0)
	arthur := r.others[0]
	arthur.mu.Lock()
	arthur.Meta.Goal, arthur.Meta.Parent, arthur.Meta.Brief = "Find the Question", "dispatcher", brief
	arthur.mu.Unlock()
	r.v.agentChanged(arthur)
	r.settle()
	var onTile, inGoal bool
	r.do(func() {
		onTile = slices.Contains(nodeTips(r.v.tiles[arthur].node), brief)
		r.v.filterGoal("Find the Question")
		inGoal = slices.Contains(nodeTexts(r.v.boardStack), brief)
	})
	if !onTile {
		t.Error("the tile does not carry the dispatcher's full prompt")
	}
	if !inGoal {
		t.Error("the goal view does not list the dispatcher's prompt")
	}
}

func TestTheGoalChipShowsItsCostAndSaysUnknownCostsAreNotCapped(t *testing.T) {
	h := newHub(nil, "")
	h.settings.GoalCapUSD = 20
	v := &View{hub: h, tiles: map[*Agent]*tile{}, body: caution.Panel()}
	v.buildBoard()
	for _, a := range []*Agent{
		wallSession(t, h, Meta{Title: "Trillian", Cwd: t.TempDir(), Goal: "Find the Question", Cost: costOf(1.5)}),
		wallSession(t, h, Meta{Provider: "codex", Title: "Eddie", Cwd: t.TempDir(), Goal: "Find the Question", Launched: true}),
	} {
		v.addTile(a)
	}
	v.layoutBoard()
	if texts := nodeTexts(v.goals); !slices.Contains(texts, "$1.50+") {
		t.Fatalf("goal chip texts %q", texts)
	}
	if !hasTip(v.goals, "cap $20.00", "1 session", "not counted") {
		t.Fatalf("goal chip tips %q", nodeTips(v.goals))
	}
}

func TestDoneGoalsSayWhenACostIsUnknown(t *testing.T) {
	g := doneGoal{}
	g.cost.add(Snapshot{CostUnknown: true})
	if costLabel(g.cost) != "Cost unknown" {
		t.Fatalf("an all-unknown cost reads %q", costLabel(g.cost))
	}
}
