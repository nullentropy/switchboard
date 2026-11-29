package main

import (
	"encoding/json"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	caution "github.com/nullentropy/caution"
	"github.com/nullentropy/caution/terminal/ui"

	"switchboard/platform"
)

func (r *openRig) do(fn func()) {
	done := make(chan struct{})
	r.v.s.Update(func() { fn(); close(done) })
	<-done
	r.settle()
}

func (r *openRig) until(t *testing.T, what string, ok func() bool) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		got := make(chan bool, 1)
		r.v.s.Update(func() { got <- ok() })
		if <-got {
			return
		}
		r.settle()
	}
	t.Fatalf("timed out waiting until %s", what)
}

func nodeTexts(n *caution.Node) []string {
	var out []string
	for _, k := range []string{"text", "label", "title"} {
		if s, ok := n.Prop(k).(string); ok && s != "" {
			out = append(out, s)
		}
	}
	if opts, ok := n.Prop("options").([]string); ok {
		out = append(out, opts...)
	}
	for _, c := range n.Children() {
		out = append(out, nodeTexts(c)...)
	}
	return out
}

func settingsTexts(r *openRig) map[string][]string {
	byTab := map[string][]string{}
	r.do(func() {
		s := r.v.settings
		for i, t := range settingsTabs {
			s.tab = -1
			s.pick(i)
			byTab[t.name] = nodeTexts(s.paneBox)
		}
	})
	return byTab
}

func TestEverySettingIsReachableFromATab(t *testing.T) {
	r := newOpenRig(t, 0, 0)
	r.v.hub.UpdateSettings(func(s *Settings) {
		s.Themes = map[string]map[string]string{"Dusk": themes["Graphite"]}
		s.Sprites = map[string]SpriteDef{"blink": {Frames: [][]string{{"#"}, {"+"}}}}
		s.Interfaces = map[string]json.RawMessage{"Focus": json.RawMessage(`{}`)}
	})
	r.do(r.v.openSettings)
	texts := settingsTexts(r)

	reach := map[string]struct{ tab, text string }{
		"Theme":        {"Appearance", "Theme"},
		"Themes":       {"Appearance", "Dusk"},
		"Interface":    {"Appearance", "Interface"},
		"Interfaces":   {"Appearance", "Focus"},
		"Sounds":       {"General", "Play a sound when a session needs you"},
		"UpdatesOff":   {"General", "Update automatically"},
		"Sprites":      {"Animations", "blink"},
		"SpritesOff":   {"Animations", spriteNames(r.v.hub.Settings())[0]},
		"Provider":     {"Agents", "Agent"},
		"Model":        {"Agents", "Model"},
		"Effort":       {"Agents", "Effort"},
		"Mode":         {"Agents", "Permissions"},
		"SessionCap":   {"Agents", "Running sessions"},
		"NoSessionCap": {"Agents", "No cap"},
		"GoalCapUSD":   {"Agents", "Goal spend cap"},
	}
	internal := []string{"WindowW", "WindowH", "Maximized", "SidebarW", "LastCwd", "SettingsTab"}
	st := reflect.TypeFor[Settings]()
	for i := range st.NumField() {
		f := st.Field(i).Name
		if slices.Contains(internal, f) {
			continue
		}
		want, ok := reach[f]
		if !ok {
			t.Errorf("Settings.%s has no place in the Settings window", f)
			continue
		}
		if !slices.Contains(texts[want.tab], want.text) {
			t.Errorf("Settings.%s: %q is not on the %s tab", f, want.text, want.tab)
		}
	}
	for _, name := range spriteNames(r.v.hub.Settings()) {
		if !slices.Contains(texts["Animations"], name) {
			t.Errorf("animation %q is not on the Animations tab", name)
		}
	}
	shiftHint := slices.ContainsFunc(texts["Appearance"], func(s string) bool { return strings.Contains(s, "Hold Shift") })
	if shiftHint != platform.ShiftAtStart {
		t.Errorf("the Shift-at-start hint shows: %v, want %v on this platform", shiftHint, platform.ShiftAtStart)
	}
	for _, want := range []string{"Dispatcher", "Check now"} {
		found := false
		for _, tx := range texts {
			found = found || slices.Contains(tx, want)
		}
		if !found {
			t.Errorf("%q is not in the Settings window", want)
		}
	}
}

func TestSettingsReopensOnTheLastTab(t *testing.T) {
	r := newOpenRig(t, 0, 0)
	r.do(r.v.openSettings)
	r.do(func() { r.v.settings.pick(settingsTabIndex("Agents")) })
	r.until(t, "the tab is saved", func() bool { return r.v.hub.Settings().SettingsTab == "Agents" })
	r.do(r.v.closeDialog)
	r.do(r.v.openSettings)
	r.until(t, "Settings reopens on Agents", func() bool {
		return r.v.settings != nil && settingsTabs[r.v.settings.tab].name == "Agents"
	})
}

func TestEscapeClosesSettingsAndModNumberSwitchesTabs(t *testing.T) {
	r := newOpenRig(t, 0, 0)
	r.v.hub.UpdateSettings(func(s *Settings) { s.SettingsTab = "" })
	r.do(r.v.openSettings)
	r.u.KeyDown(ui.Key{Name: "2", Meta: platform.ModKey == "cmd", Ctrl: platform.ModKey == "ctrl"})
	r.until(t, "the second tab is shown", func() bool { return r.v.settings != nil && r.v.settings.tab == 1 })
	r.u.KeyDown(ui.Key{Name: "Escape"})
	r.until(t, "Settings closes", func() bool { return r.v.dialog == nil && r.v.settings == nil })
}

func shortcutLabels(w ui.Widget, out *[]*ui.Label) {
	if l, ok := w.(*ui.Label); ok && strings.HasPrefix(l.Text, platform.ModLabel) && len(l.Text) == len(platform.ModLabel)+1 {
		*out = append(*out, l)
	}
	for _, c := range w.Base().Kids {
		shortcutLabels(c, out)
	}
}

func settingsDialog(w ui.Widget) ui.Widget {
	if d, ok := w.(*ui.Dialog); ok && d.Title == "Settings" {
		return d
	}
	for _, c := range w.Base().Kids {
		if d := settingsDialog(c); d != nil {
			return d
		}
	}
	return nil
}

func TestSettingsTabShortcutsShareARightEdge(t *testing.T) {
	r := newOpenRig(t, 0, 0)
	r.do(r.v.openSettings)
	r.frame()
	var labels []*ui.Label
	shortcutLabels(settingsDialog(r.u.Root), &labels)
	if len(labels) != len(settingsTabs) {
		t.Fatalf("found %d shortcut labels, want %d", len(labels), len(settingsTabs))
	}
	for _, l := range labels[1:] {
		b, first := l.Bounds, labels[0].Bounds
		if b.X != first.X || b.W != first.W {
			t.Errorf("%s spans x %v..%v, %s spans %v..%v", l.Text, b.X, b.X+b.W, labels[0].Text, first.X, first.X+first.W)
		}
	}
}

func findNamed(n *caution.Node, label string) *caution.Node {
	if n.Prop("label") == label || n.Prop("text") == label {
		return n
	}
	for _, k := range n.Children() {
		if hit := findNamed(k, label); hit != nil {
			return hit
		}
	}
	return nil
}

func TestAppearanceNamesThemeAndInterfaceOnce(t *testing.T) {
	r := newOpenRig(t, 0, 0)
	r.do(r.v.openSettings)
	texts := settingsTexts(r)["Appearance"]
	for _, word := range []string{"Theme", "Interface"} {
		if n := slices.Index(texts, word); n < 0 || slices.Index(texts[n+1:], word) >= 0 {
			t.Errorf("%q shows %d times on Appearance: %q", word, strings.Count(strings.Join(texts, "\n")+"\n", word+"\n"), texts)
		}
	}
}

func TestResetToDefaultPutsTheDefaultInterfaceBack(t *testing.T) {
	r := newOpenRig(t, 0, 0)
	r.v.hub.UpdateSettings(func(s *Settings) {
		s.Interfaces = map[string]json.RawMessage{"Milliways": json.RawMessage(`{}`)}
		s.Interface = "Milliways"
	})
	r.do(r.v.openSettings)
	var btn *caution.Node
	r.do(func() {
		s := r.v.settings
		s.tab = -1
		s.pick(settingsTabIndex("Appearance"))
		btn = findNamed(s.paneBox, "Reset to Default")
	})
	if btn == nil {
		t.Fatal("Appearance has no Reset to Default button")
	}
	r.do(func() { uiClick(t, btn) })
	r.until(t, "the interface is Default", func() bool { return r.v.hub.Settings().Interface == "" })
}
