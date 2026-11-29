package main

import (
	"encoding/json"
	"reflect"
	"slices"
	"testing"
	"time"

	"github.com/nullentropy/caution/terminal/gfx"
	"github.com/nullentropy/caution/terminal/ui"
)

func findLabel(w ui.Widget, text string) *ui.Label {
	if l, ok := w.(*ui.Label); ok && l.Text == text {
		return l
	}
	for _, k := range w.Base().Kids {
		if l := findLabel(k, text); l != nil {
			return l
		}
	}
	return nil
}

func (r *openRig) setState(a *Agent, s State) {
	a.mu.Lock()
	a.State = s
	a.mu.Unlock()
	r.v.agentChanged(a)
	r.settle()
}

func TestASectionAppearingOrEmptyingKeepsTheRestOfTheBoardsWidgets(t *testing.T) {
	r := newOpenRig(t, 2, 2)
	ford, arthur := r.others[0], r.others[1]
	r.v.s.Update(r.v.closeFocus)
	r.setState(ford, Ready)
	r.setState(arthur, Working)
	head, tile := findLabel(r.u.Root, "DONE"), findLabel(r.u.Root, ford.Meta.Title)
	if head == nil || tile == nil {
		t.Fatal("the board has no Done section with Ford's tile")
	}
	for _, s := range []State{NeedsYou, Working} {
		r.setState(arthur, s)
		if findLabel(r.u.Root, "DONE") != head || findLabel(r.u.Root, ford.Meta.Title) != tile {
			t.Fatalf("moving Arthur to %v rebuilt the Done section", s)
		}
	}
}

func fadeOf(w ui.Widget) float64 {
	return reflect.ValueOf(w.Base()).Elem().FieldByName("fadeR").Float()
}

func fading(w ui.Widget) bool {
	return fadeOf(w) > 0 || slices.ContainsFunc(w.Base().Kids, fading)
}

func fadingFrom(w ui.Widget) ui.Widget {
	for ; w != nil; w = w.Base().Parent {
		if fadeOf(w) > 0 {
			return w
		}
	}
	return nil
}

func fadingBesides(w, skip ui.Widget) bool {
	return w != skip && (fadeOf(w) > 0 || slices.ContainsFunc(w.Base().Kids, func(k ui.Widget) bool { return fadingBesides(k, skip) }))
}

func (r *openRig) step(fn func()) {
	r.settle()
	for i := 0; i < 50 && fading(r.u.Root); i++ {
		time.Sleep(20 * time.Millisecond)
		r.u.BuildFrame(&gfx.DisplayList{}, 1400, 900)
	}
	r.v.s.Update(fn)
	<-r.wake
	r.cl.Pump()
	r.u.BuildFrame(&gfx.DisplayList{}, 1400, 900)
}

func (r *openRig) fades(fn func()) bool {
	r.step(fn)
	faded := fading(r.u.Root)
	r.settle()
	return faded
}

func TestASessionJoiningMidSectionFadesInAloneAndTheTilesAfterItKeepTheirWidgets(t *testing.T) {
	r := newOpenRig(t, 2, 2)
	ford, arthur := r.others[0], r.others[1]
	r.v.s.Update(r.v.closeFocus)
	r.setState(ford, Ready)
	r.setState(arthur, Working)
	before := findLabel(r.u.Root, arthur.Meta.Title)
	ford.mu.Lock()
	ford.State = Working
	ford.mu.Unlock()
	r.step(func() { r.v.updateTile(ford, ford.Snapshot()) })
	if findLabel(r.u.Root, arthur.Meta.Title) != before {
		t.Fatal("Ford joining Working ahead of Arthur rebuilt Arthur's tile")
	}
	joined := fadingFrom(findLabel(r.u.Root, ford.Meta.Title))
	if joined == nil {
		t.Fatal("Ford's tile joined Working without fading in")
	}
	if fadingBesides(r.u.Root, joined) {
		t.Fatal("Ford joining Working faded in more than Ford's tile")
	}
}

func TestSwitchingFromAnInterfaceBackToDefaultSwapsWithoutAFade(t *testing.T) {
	r := newOpenRig(t, 2, 2)
	r.v.s.Update(r.v.closeFocus)
	r.step(func() {
		r.v.hub.settings.Interfaces = map[string]json.RawMessage{"Focus": json.RawMessage(demoInterface)}
		r.v.hub.settings.Interface = "Focus"
		r.v.loadUI()
		r.v.applyUI()
	})
	if r.fades(func() {
		r.v.hub.settings.Interface = ""
		r.v.loadUI()
		r.v.applyUI()
	}) {
		t.Fatal("switching from Focus back to Default faded the window in")
	}
}

func TestSwitchingToAnInterfaceAndRefreshingItSwapsWithoutAFade(t *testing.T) {
	r := newOpenRig(t, 2, 2)
	r.v.s.Update(r.v.closeFocus)
	if r.fades(func() {
		r.v.hub.settings.Interfaces = map[string]json.RawMessage{"Heart of Gold": json.RawMessage(demoInterface)}
		r.v.hub.settings.Interface = "Heart of Gold"
		r.v.loadUI()
		r.v.applyUI()
	}) {
		t.Fatal("switching to Heart of Gold faded the window in")
	}
	if r.fades(r.v.refreshUI) {
		t.Fatal("refreshing Heart of Gold faded it in again")
	}
}
