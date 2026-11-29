package main

import (
	"fmt"
	"reflect"
	"strings"
	"testing"

	caution "github.com/nullentropy/caution"
	"golang.org/x/image/font/sfnt"
)

func anchorAt(t *testing.T, n *caution.Node, side string) float64 {
	t.Helper()
	m, _ := n.Prop("anchors").(map[string]any)
	v, ok := m[side].(float64)
	if !ok {
		t.Fatalf("no %s anchor in %v", side, m)
	}
	return v
}

func animated(n *caution.Node) []*caution.Node {
	var out []*caution.Node
	if n.Prop("animate") == true {
		out = append(out, n)
	}
	if fx, ok := n.Prop("effect").(map[string]any); ok && fx["animate"] == true {
		out = append(out, n)
	}
	for _, k := range n.Children() {
		out = append(out, animated(k)...)
	}
	return out
}

func TestAWorkingTilePulsesItsWholeBodyInsideItsRing(t *testing.T) {
	for _, st := range []State{Working, Starting} {
		for _, selected := range []bool{false, true} {
			what := fmt.Sprintf("%v, selected=%v", st, selected)
			tl := newTile(&View{}, &Agent{})
			tl.update(Snapshot{State: st, Meta: Meta{Title: "Heart of Gold", Cwd: "/magrathea"}})
			tl.setSelected(selected)
			ring, rw := "$edgeSoft", 1.0
			if selected {
				ring, rw = "$stWork", 2.0
			}
			checkFrame(t, what, tl.node, "$workBg", ring, rw)
			kids := tl.pulse.Children()
			if len(kids) != 1 || kids[0].Prop("frag") != pulseFrag || kids[0].Prop("animate") != true {
				t.Fatalf("%s: the tile does not pulse: %v", what, kids)
			}
			for _, side := range []string{"top", "left", "right", "bottom"} {
				if x := anchorAt(t, tl.pulse, side); x != rw {
					t.Errorf("%s: the pulse's %s sits %vpx in, want %v inside the ring", what, side, x, rw)
				}
			}
			u := kids[0].Prop("uniforms").(map[string]float64)
			if u["rad"] != tileRadius-rw {
				t.Errorf("%s: the pulse rounds at %v, want the ring's inner radius %v", what, u["rad"], tileRadius-rw)
			}
			r, g, b := tokenRGB(tl.v.set, "stWork")
			if u["tintR"] != r || u["tintG"] != g || u["tintB"] != b {
				t.Errorf("%s: the pulse tint is %v, want the theme's work colour", what, u)
			}
			r, g, b = tokenRGB(tl.v.set, "workBg")
			if u["baseR"] != r || u["baseG"] != g || u["baseB"] != b {
				t.Errorf("%s: the pulse dithers from %v, want the working fill", what, u)
			}
		}
	}
}

func TestOnlyWorkingTilesPulse(t *testing.T) {
	tl := newTile(&View{}, &Agent{})
	tl.update(Snapshot{State: Working, Meta: Meta{Title: "marvin", Cwd: "/heart-of-gold"}})
	for _, st := range []State{Stopped, NeedsYou, Ready, Failed, Interrupted, Waiting, Background} {
		s := Snapshot{State: st, Meta: Meta{Title: "marvin", Cwd: "/heart-of-gold"}}
		if st == NeedsYou {
			s.Pending = []*Pending{{ReqID: "42", Tool: "Bash", Input: map[string]any{"command": "sleep 60"}}}
		}
		tl.update(s)
		if n := len(tl.pulse.Children()); n != 0 {
			t.Errorf("%v: the tile still pulses", st)
		}
		if a := animated(tl.node); len(a) != 0 {
			t.Errorf("%v: %d animated nodes keep an idle board redrawing", st, len(a))
		}
	}
}

func checkFrame(t *testing.T, what string, n *caution.Node, bg, ring string, ringW float64) {
	t.Helper()
	if got := n.Prop("bg"); got != bg {
		t.Errorf("%s: the fill is %v, want %v", what, got, bg)
	}
	if got, w := n.Prop("borderColor"), n.Prop("borderWidth"); got != ring || w != ringW {
		t.Errorf("%s: the ring is %v %vpx, want %v %vpx", what, got, w, ring, ringW)
	}
}

func TestANeedsYouCardKeepsItsTintAndRingsAmberOnlyWhenTargeted(t *testing.T) {
	tl := newTile(&View{}, &Agent{})
	tl.update(Snapshot{State: NeedsYou, Meta: Meta{Title: "trillian", Cwd: "/heart-of-gold"},
		Pending: []*Pending{{ReqID: "42", Tool: "Bash", Input: map[string]any{"command": "npm install babel-fish"}}}})
	if len(tl.targets) != 2 {
		t.Fatalf("a needs-you tile has %d framed cards, want card and row", len(tl.targets))
	}
	for _, f := range tl.targets {
		checkFrame(t, "untargeted", f, "$needBg", "$edgeSoft", 1)
	}
	tl.setTarget(true)
	for _, f := range tl.targets {
		checkFrame(t, "targeted", f, "$needBg", "$stNeed", 2)
	}
}

func TestAFailedTileRingsRedOnlyWhenSelected(t *testing.T) {
	tl := newTile(&View{}, &Agent{})
	tl.update(Snapshot{State: Failed, Err: "Codex is not logged in.", Meta: Meta{Title: "vogons", Cwd: "/vogon-fleet"}})
	checkFrame(t, "failed", tl.node, "$panel", "$edgeSoft", 1)
	tl.setSelected(true)
	checkFrame(t, "failed, selected", tl.node, "$panel", "$stFail", 2)
	tl.update(Snapshot{State: Ready, Meta: Meta{Title: "vogons", Cwd: "/vogon-fleet"}})
	checkFrame(t, "ready, selected", tl.node, "$panel", "$accent", 2)
}

func TestAWorkingMarkOrbitsInTheThemesWorkColourAndRetintsWithTheTheme(t *testing.T) {
	dark, light := Settings{Theme: "Gruvbox"}, Settings{Theme: "Paper"}
	tint := func(set Settings) map[string]float64 {
		r, g, b := tokenRGB(set, "stWork")
		return orbitUniforms([3]float64{r, g, b}, [3]float64{r, g, b}, 0, 0)
	}
	m := newMark(dark, nil, icLoader, 14, "$stWork")
	if m.orbit == nil || m.glyph.Prop("text") != "" || !reflect.DeepEqual(m.orbit.Prop("uniforms"), tint(dark)) {
		t.Fatalf("working mark: orbit %v glyph %q", m.orbit, m.glyph.Prop("text"))
	}
	m.retint(light)
	if !reflect.DeepEqual(m.orbit.Prop("uniforms"), tint(light)) {
		t.Fatalf("after the theme change the orbit is tinted %v", m.orbit.Prop("uniforms"))
	}
	m.set(light, icCheck, "$stReady")
	if m.orbit != nil || len(m.box.Children()) != 1 || m.glyph.Prop("text") != icCheck {
		t.Fatalf("a ready mark keeps the orbit or loses its glyph")
	}
}

func TestEveryTileHasOneEdge(t *testing.T) {
	states := []State{Stopped, Starting, Working, NeedsYou, Ready, Failed, Interrupted, Waiting, Background}
	for _, st := range states {
		for _, selected := range []bool{false, true} {
			what := fmt.Sprintf("%v, selected=%v", st, selected)
			tl := newTile(&View{}, &Agent{})
			s := Snapshot{State: st, Meta: Meta{Title: "marvin", Cwd: "/heart-of-gold"}}
			switch st {
			case Background:
				s.Subs = []Sub{{ID: "t1", Kind: "command", BG: true}}
			case NeedsYou:
				s.Pending = []*Pending{{ReqID: "42", Tool: "Bash", Input: map[string]any{"command": "sleep 60"}}}
			case Failed:
				s.Err = "Codex is not logged in."
			}
			tl.update(s)
			tl.setSelected(selected)
			checkOneEdge(t, what, tl.node)
			for _, n := range tl.targets {
				checkOneEdge(t, what+", inbox", n)
			}
		}
	}
}

func checkOneEdge(t *testing.T, what string, n *caution.Node) {
	t.Helper()
	bw, _ := n.Prop("borderWidth").(float64)
	if bw <= 0 || n.Prop("borderColor") == nil {
		t.Errorf("%s: the tile draws no border of its own", what)
	}
	if n.Prop("bg") == n.Prop("borderColor") {
		t.Errorf("%s: the tile's fill is its ring colour %v, so its edge comes from a layer drawn over it", what, n.Prop("bg"))
	}
	for _, k := range n.Children() {
		if k.Prop("bg") == nil {
			continue
		}
		m, _ := k.Prop("anchors").(map[string]any)
		for side, v := range m {
			if x, ok := v.(float64); ok && side != "centerX" && side != "centerY" && x < bw {
				t.Errorf("%s: a %v layer sits %vpx from the %s edge, inside the %vpx border", what, k.Prop("bg"), x, side, bw)
			}
		}
	}
}

func TestTrailMarksRenderInTheMonoFont(t *testing.T) {
	f, err := sfnt.Parse(monoFont)
	if err != nil {
		t.Fatal(err)
	}
	var buf sfnt.Buffer
	tl := newTile(&View{}, &Agent{})
	tl.updateTrail(Snapshot{Entries: []Entry{
		{Kind: EntryTool, Tool: "Bash", Text: "sleep 60", Failed: true},
		{Kind: EntryTool, Tool: "Bash", Text: "sleep 60", BG: true},
	}})
	line := tl.trail.Prop("text").(string)
	for _, r := range line {
		if g, _ := f.GlyphIndex(&buf, r); g == 0 {
			t.Errorf("the trail %q uses %q (%U), which JetBrains Mono cannot draw", line, r, r)
		}
	}
	for _, want := range []string{"sleep 60 failed", "sleep 60 in background"} {
		if !strings.Contains(line, want) {
			t.Errorf("the trail %q does not say %q", line, want)
		}
	}
}
