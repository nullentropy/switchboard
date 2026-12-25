package main

import (
	"fmt"
	"strings"
	"testing"
	"time"

	caution "github.com/nullentropy/caution"
	"github.com/nullentropy/caution/cautiontest"

	"switchboard/widget"
)

func longConversation(n int) []Entry {
	t0 := time.Date(2026, 11, 1, 9, 0, 0, 0, time.UTC)
	reply := "Here is where things stand. **Three sessions** are working, one is `waiting` on you.\n\n" +
		"- The parser session finished and its tests pass.\n- The docs session is reviewing `README.md`.\n- The rail session needs an answer.\n\n" +
		"I will check back when the next one finishes."
	tools := []string{"mcp__switchboard__list_sessions", "mcp__switchboard__send", "Bash", "Read", "mcp__switchboard__show_widget"}
	var es []Entry
	widgets := 0
	for i := 0; len(es) < n; i++ {
		switch i % 10 {
		case 0:
			es = append(es, Entry{Kind: EntryUser, Text: fmt.Sprintf("How are the sessions doing? (%d)", i)})
		case 1, 5, 8:
			es = append(es, Entry{Kind: EntryAssistant, Text: reply})
		case 9:
			if widgets < widget.MaxIDs {
				widgets++
				es = append(es, Entry{Kind: EntryWidget, Widget: sampleWidget(widgets)})
				continue
			}
			es = append(es, Entry{Kind: EntryAssistant, Text: reply})
		default:
			tool := tools[i%len(tools)]
			es = append(es, Entry{Kind: EntryTool, Tool: tool, Text: tool + " {\"session\":\"parser\"}",
				Detail: strings.Repeat("output line\n", 8), Rev: 1, Start: t0, End: t0.Add(2 * time.Second)})
		}
	}
	return es[:n]
}

func sampleWidget(i int) *widget.Widget {
	id := fmt.Sprintf("w%d", i)
	if i%2 == 0 {
		vals := make([]float64, 24)
		labels := make([]string, 24)
		for k := range vals {
			vals[k] = float64((k*7+i)%13 + 1)
			labels[k] = fmt.Sprint(k)
		}
		return &widget.Widget{ID: id, Kind: "chart", Title: "Turn times",
			Chart: &widget.Chart{Type: "bar", Labels: labels, Unit: "s", Series: []widget.Series{{Name: "turn", Values: vals}}}}
	}
	t := &widget.Table{Columns: []widget.Column{{Title: "Session"}, {Title: "State"}, {Title: "Files", Align: "right"}, {Title: "Branch", Mono: true}}}
	for k := range 8 {
		t.Rows = append(t.Rows, widget.Row{Cells: []string{fmt.Sprintf("session %d", k), "working", fmt.Sprint(k * 3), "feature/x"}})
	}
	return &widget.Widget{ID: id, Kind: "table", Title: "Sessions", Table: t}
}

type openRig struct {
	v      *View
	disp   *Agent
	others []*Agent
	w      *cautiontest.Window
}

func newOpenRig(t testing.TB, dispN, sessN int) *openRig {
	r := &openRig{disp: &Agent{}}
	r.disp.Meta.Title = "Dispatcher"
	r.disp.Entries = longConversation(dispN)
	for i := range 2 {
		a := &Agent{}
		a.Meta.Title = fmt.Sprintf("session %d", i)
		a.Entries = longConversation(sessN)
		r.others = append(r.others, a)
	}
	ready := make(chan *View, 1)
	hub := testHub(t, nil, "")
	hub.loading.Wait()
	hub.Dispatcher = r.disp
	hub.agents = r.others
	r.w = cautiontest.Open(t, func(s *caution.Session) caution.Node {
		v := &View{s: s, hub: hub, tiles: map[*Agent]*tile{}, set: hub.Settings(), disp: dispatcherLine{lastState: -1}}
		root := v.build()
		v.showFocus(r.others[0])
		ready <- v
		return root
	}, cautiontest.Options{W: 1400, H: 900})
	select {
	case r.v = <-ready:
	case <-time.After(5 * time.Second):
		t.Fatal("the session never mounted")
	}
	return r
}

func (r *openRig) frame() time.Duration {
	start := time.Now()
	r.w.Frame()
	return time.Since(start)
}

type openTiming struct{ build, wire, apply, frame, total time.Duration }

func (r *openRig) open(a *Agent) openTiming {
	var tm openTiming
	done := make(chan struct{})
	start := time.Now()
	r.v.s.Update(func() {
		b := time.Now()
		r.v.switchTo(a)
		tm.build = time.Since(b)
		close(done)
	})
	<-done
	r.w.Wait()
	got := time.Now()
	r.w.Pump()
	tm.apply = time.Since(got)
	tm.wire = got.Sub(start) - tm.build
	tm.frame = r.frame()
	tm.total = time.Since(start)
	r.w.Settle()
	return tm
}

func BenchmarkOpenConversation(b *testing.B) {
	for _, n := range []int{50, 500, 2000} {
		r := newOpenRig(b, n, 50)
		b.Run(fmt.Sprintf("dispatcher/%d", n), func(b *testing.B) {
			var sum openTiming
			for b.Loop() {
				r.open(r.others[1])
				tm := r.open(r.disp)
				sum.build += tm.build
				sum.wire += tm.wire
				sum.apply += tm.apply
				sum.frame += tm.frame
				sum.total += tm.total
			}
			report(b, sum)
		})
		r2 := newOpenRig(b, 50, n)
		b.Run(fmt.Sprintf("session/%d", n), func(b *testing.B) {
			var sum openTiming
			for b.Loop() {
				r2.open(r2.others[1])
				tm := r2.open(r2.others[0])
				sum.build += tm.build
				sum.wire += tm.wire
				sum.apply += tm.apply
				sum.frame += tm.frame
				sum.total += tm.total
			}
			report(b, sum)
		})
	}
}

func report(b *testing.B, s openTiming) {
	n := float64(b.N) * 1e6
	b.ReportMetric(float64(s.build)/n, "build-ms")
	b.ReportMetric(float64(s.wire)/n, "wire-ms")
	b.ReportMetric(float64(s.apply)/n, "apply-ms")
	b.ReportMetric(float64(s.frame)/n, "frame-ms")
	b.ReportMetric(float64(s.total)/n, "open-ms")
}
