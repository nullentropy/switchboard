package main

import (
	"testing"

	caution "github.com/nullentropy/caution"
)

func TestJAndKInTheSessionListReachTheDispatcherRow(t *testing.T) {
	d, one, two := &Agent{}, &Agent{}, &Agent{}
	name := map[*Agent]string{d: "dispatcher", one: "Ford", two: "Zaphod"}
	sessions := []*Agent{one, two}
	steps := []struct {
		from *Agent
		dir  int
		want *Agent
	}{
		{one, -1, d},
		{d, 1, one},
		{d, -1, two},
		{two, 1, d},
		{one, 1, two},
	}
	for _, st := range steps {
		if got := railStep(d, sessions, st.from, st.dir); got != st.want {
			t.Errorf("from %s by %d: got %s, want %s", name[st.from], st.dir, name[got], name[st.want])
		}
	}
	if got := railStep(d, sessions, &Agent{}, 1); got != nil {
		t.Errorf("from a session not in the list: got %s, want nothing", name[got])
	}
}

func railView(d *Agent, sessions ...*Agent) *View {
	v := &View{hub: &Hub{Dispatcher: d}, tiles: map[*Agent]*tile{}, body: caution.Panel()}
	v.buildBoard()
	for _, a := range sessions {
		v.addTile(a)
	}
	v.buildShell()
	v.focus = &focusView{v: v, a: sessions[0]}
	return v
}

func TestRemovingTheOpenSessionOpensItsNeighbourInTheSessionList(t *testing.T) {
	d, one, two, three := &Agent{}, &Agent{}, &Agent{}, &Agent{}
	name := map[*Agent]string{d: "dispatcher", one: "Ford", two: "Zaphod", three: "Trillian"}
	cases := []struct {
		sessions []*Agent
		removed  *Agent
		want     *Agent
	}{
		{[]*Agent{one, two, three}, two, three},
		{[]*Agent{one, two, three}, three, two},
		{[]*Agent{one, two, three}, one, two},
		{[]*Agent{one}, one, d},
	}
	for _, c := range cases {
		if got := afterRemoval(d, c.sessions, c.removed); got != c.want {
			t.Errorf("removing %s: got %s, want %s", name[c.removed], name[got], name[c.want])
		}
	}
}
