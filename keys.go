package main

import (
	"fmt"
	"maps"
	"runtime"
	"slices"
	"strings"

	"github.com/nullentropy/caution/wire"

	"switchboard/platform"
)

type keyScope int

const (
	scopeApp keyScope = 1 << iota
	scopeReview
	scopeBoth = scopeApp | scopeReview
)

type keyAction struct {
	id, title, group string
	keys             []string
	scope            keyScope
	fixed            bool
}

var keyGroups = []string{"General", "Sessions", "Open session", "Review", "Settings"}

func keyTable() []keyAction {
	mod := func(k string) string { return platform.ModKey + "+" + k }
	t := []keyAction{
		{"palette", "Commands: every action and session", "General", []string{mod("k"), "/"}, scopeBoth, false},
		{"search", "Search every session, archived ones too", "General", []string{mod("shift+f")}, scopeApp, false},
		{"new", "New session", "General", []string{mod("n")}, scopeApp, false},
		{"write", "Write in the open session, or ask the dispatcher", "General", []string{mod("l")}, scopeApp, false},
		{"dispatcher", "Switch to the dispatcher", "General", []string{mod("d")}, scopeApp, false},
		{"all", "All sessions", "General", nil, scopeApp, false},
		{"settings", "Settings", "General", []string{mod(",")}, scopeBoth, false},
		{"shortcuts", "Keyboard shortcuts", "General", []string{"shift+/", "?", "shift+?"}, scopeBoth, false},
		{"back", "Leave the message box, then back to all sessions", "General", []string{"escape"}, scopeBoth, true},
		{"zoomIn", "Zoom in", "General", []string{mod("="), mod("shift+="), mod("+")}, scopeBoth, false},
		{"zoomOut", "Zoom out", "General", []string{mod("-")}, scopeBoth, false},
		{"zoomReset", "Actual size", "General", []string{mod("0")}, scopeBoth, false},

		{"next", "Next session", "Sessions", []string{"j"}, scopeApp, false},
		{"prev", "Previous session", "Sessions", []string{"k"}, scopeApp, false},
		{"up", "Select the session above", "Sessions", []string{"up"}, scopeApp, false},
		{"down", "Select the session below", "Sessions", []string{"down"}, scopeApp, false},
		{"left", "Select the session to the left", "Sessions", []string{"left"}, scopeApp, false},
		{"right", "Select the session to the right", "Sessions", []string{"right"}, scopeApp, false},
		{"open", "Open the selected session, write in the open one, or send the answers to a question", "Sessions", []string{"enter", "o"}, scopeApp, false},
		{"need", "Jump to the next session that needs you", "Sessions", []string{mod("j")}, scopeApp, false},
		{"allow", "Allow what the selected or first waiting session asks", "Sessions", []string{"a", mod("y")}, scopeApp, false},
		{"always", "Always allow it for that session", "Sessions", []string{"shift+a", mod("shift+y")}, scopeApp, false},
		{"deny", "Deny it", "Sessions", []string{"d", mod("shift+d")}, scopeApp, false},
		{"interrupt", "Interrupt the turn", "Sessions", []string{".", mod(".")}, scopeApp, false},
		{"edit", "Edit the newest pending message", "Sessions", []string{mod("e")}, scopeApp, false},
		{"sendNow", "Interrupt and send pending messages now", "Sessions", []string{mod("shift+e")}, scopeApp, false},
		{"rename", "Rename", "Sessions", []string{"r"}, scopeApp, false},
		{"remove", "Remove", "Sessions", []string{mod("backspace")}, scopeApp, false},
		{"review", "Review the session's change", "Sessions", []string{mod("r")}, scopeApp, false},

		{"find", "Find text in the open session", "Open session", []string{mod("f")}, scopeApp, false},
		{"findNext", "Next match", "Open session", []string{mod("g")}, scopeApp, false},
		{"findPrev", "Previous match", "Open session", []string{mod("shift+g")}, scopeApp, false},
		{"term", "A shell in the session's folder", "Open session", []string{mod("t")}, scopeApp, false},
		{"hyprfocus", "Hyprfocus: only the open session, until pressed again or Esc", "Open session", []string{mod("shift+h")}, scopeApp, false},
		{"changes", "Show what the session changed in its folder", "Open session", []string{"c", mod("shift+c")}, scopeApp, false},
		{"noteNext", "In Changes, go to the next note", "Open session", []string{"n"}, scopeApp, false},
		{"notePrev", "In Changes, go to the previous note", "Open session", []string{"shift+n"}, scopeApp, false},

		{"rvNext", "Next change", "Review", []string{"j"}, scopeReview, false},
		{"rvPrev", "Previous change", "Review", []string{"k"}, scopeReview, false},
		{"rvFileNext", "Next file", "Review", []string{"down"}, scopeReview, false},
		{"rvFilePrev", "Previous file", "Review", []string{"up"}, scopeReview, false},
		{"rvComment", "Comment on the selected lines", "Review", []string{"c"}, scopeReview, false},
		{"rvSplit", "Switch between unified and side by side", "Review", []string{"s"}, scopeReview, false},
		{"rvWhole", "Show the whole file", "Review", []string{"w"}, scopeReview, false},
		{"rvNoteNext", "Next note", "Review", []string{"n"}, scopeReview, false},
		{"rvNotePrev", "Previous note", "Review", []string{"shift+n"}, scopeReview, false},
		{"rvAsk", "Ask about this change", "Review", []string{mod("l")}, scopeReview, false},
	}
	for i, tab := range settingsTabs {
		t = append(t, keyAction{fmt.Sprintf("tab%d", i+1), "Settings: " + tab.name, "Settings", []string{mod(fmt.Sprint(i + 1))}, scopeBoth, false})
	}
	for i := range t {
		for j, k := range t[i].keys {
			t[i].keys[j] = normCombo(k)
		}
	}
	return t
}

func normCombo(k string) string {
	if c, err := wire.Combo(k); err == nil {
		return c
	}
	return k
}

type keymap struct {
	acts []keyAction
	keys map[string][]string
}

func newKeymap(over map[string][]string) keymap {
	m := keymap{acts: keyTable(), keys: map[string][]string{}}
	for _, a := range m.acts {
		ks := a.keys
		if o, ok := over[a.id]; ok && !a.fixed {
			ks = nil
			for _, k := range o {
				ks = append(ks, normCombo(k))
			}
		}
		m.keys[a.id] = ks
	}
	return m
}

func (m keymap) action(id string) (keyAction, bool) {
	i := slices.IndexFunc(m.acts, func(a keyAction) bool { return a.id == id })
	if i < 0 {
		return keyAction{}, false
	}
	return m.acts[i], true
}

func (m keymap) changed(id string) bool {
	a, ok := m.action(id)
	return ok && !slices.Equal(a.keys, m.keys[id])
}

func (m keymap) combos() ([]string, map[string][]string) {
	var order []string
	by := map[string][]string{}
	for _, a := range m.acts {
		for _, k := range m.keys[a.id] {
			if _, ok := by[k]; !ok {
				order = append(order, k)
			}
			by[k] = append(by[k], a.id)
		}
	}
	return order, by
}

func (m keymap) users(combo, except string) []string {
	self, _ := m.action(except)
	var out []string
	for _, a := range m.acts {
		if a.id == except || (except != "" && a.scope&self.scope == 0) {
			continue
		}
		if slices.Contains(m.keys[a.id], combo) {
			out = append(out, a.id)
		}
	}
	return out
}

func (m keymap) conflicts() map[string][]string {
	out := map[string][]string{}
	for _, a := range m.acts {
		for _, k := range m.keys[a.id] {
			if u := m.users(k, a.id); len(u) > 0 {
				out[a.id] = append(out[a.id], u...)
			}
		}
	}
	return out
}

func (m keymap) label(id string) string {
	var out []string
	for _, k := range m.keys[id] {
		if l := comboLabel(k); !slices.Contains(out, l) {
			out = append(out, l)
		}
	}
	return strings.Join(out, "  ")
}

func (m keymap) menuKey(id string) string {
	for _, k := range m.keys[id] {
		if strings.Contains(k, "+") && !strings.HasPrefix(k, "shift+") {
			return k
		}
	}
	return ""
}

func (m keymap) with(id string, keys []string) map[string][]string {
	out := map[string][]string{}
	for _, a := range m.acts {
		if a.id == id {
			if !slices.Equal(keys, a.keys) {
				out[id] = slices.Clone(keys)
			}
			continue
		}
		if m.changed(a.id) {
			out[a.id] = slices.Clone(m.keys[a.id])
		}
	}
	return out
}

func (m keymap) take(id, combo string, keys []string) map[string][]string {
	n := keymap{acts: m.acts, keys: maps.Clone(m.keys)}
	for _, u := range m.users(combo, id) {
		n.keys[u] = slices.DeleteFunc(slices.Clone(n.keys[u]), func(k string) bool { return k == combo })
	}
	return n.with(id, keys)
}

func replaceKey(keys []string, idx int, c string) []string {
	var out []string
	if idx < 0 || idx >= len(keys) {
		out = slices.Clone(keys)
	} else {
		old := comboLabel(keys[idx])
		for i, k := range keys {
			switch {
			case i == idx && c != "":
				out = append(out, c)
			case comboLabel(k) != old:
				out = append(out, k)
			}
		}
	}
	if (idx < 0 || idx >= len(keys)) && c != "" {
		out = append(out, c)
	}
	var uniq []string
	for _, k := range out {
		if !slices.Contains(uniq, k) {
			uniq = append(uniq, k)
		}
	}
	return uniq
}

func checkKey(def []string, combo string) (string, error) {
	c, err := wire.Combo(combo)
	if err != nil {
		return "", fmt.Errorf("Pick a key.")
	}
	if slices.Contains(def, c) {
		return plainNote(c), nil
	}
	parts := strings.Split(c, "+")
	key := parts[len(parts)-1]
	mods := parts[:len(parts)-1]
	has := func(m string) bool { return slices.Contains(mods, m) }
	mod := platform.ModKey
	switch {
	case key == "escape":
		return "", fmt.Errorf("Esc always goes back.")
	case key == "tab":
		return "", fmt.Errorf("Tab moves between fields.")
	case slices.Contains([]string{mod + "+a", mod + "+c", mod + "+v", mod + "+x", mod + "+z", mod + "+shift+z"}, c),
		slices.Contains([]string{"up", "down", "left", "right"}, key) && len(mods) > 0,
		(key == "backspace" || key == "delete") && (has("cmd") || has("alt") || has("ctrl")):
		return "", fmt.Errorf("Text fields use %s for editing.", comboLabel(c))
	case runtime.GOOS == "darwin" && slices.Contains([]string{"cmd+q", "cmd+h", "cmd+m", "cmd+space"}, c):
		return "", fmt.Errorf("macOS uses %s.", comboLabel(c))
	}
	return plainNote(c), nil
}

func plainNote(c string) string {
	if strings.Contains(c, "cmd+") || strings.Contains(c, "ctrl+") || strings.Contains(c, "alt+") {
		return ""
	}
	return "Works when you are not typing in a text field."
}

var keyNames = map[string]string{
	"space": "space", " ": "space", "enter": "enter", "return": "enter", "↩": "enter",
	"esc": "escape", "escape": "escape", "backspace": "backspace", "⌫": "backspace",
	"delete": "delete", "del": "delete", "tab": "tab",
	"up": "up", "down": "down", "left": "left", "right": "right",
	"↑": "up", "↓": "down", "←": "left", "→": "right",
	"home": "home", "end": "end", "pageup": "pageup", "pagedown": "pagedown",
	"page up": "pageup", "page down": "pagedown",
}

func parseKeyName(s string) (string, bool) {
	if s == " " {
		return "space", true
	}
	s = strings.ToLower(strings.TrimSpace(s))
	if k, ok := keyNames[s]; ok {
		return k, true
	}
	if len([]rune(s)) == 1 && s != "+" {
		return s, true
	}
	var n int
	if _, err := fmt.Sscanf(s, "f%d", &n); err == nil && n >= 1 && n <= 20 && s == fmt.Sprintf("f%d", n) {
		return s, true
	}
	return "", false
}

var keyGlyphs = map[string]string{
	"up": "↑", "down": "↓", "left": "←", "right": "→", "enter": "Enter", "escape": "Esc",
	"backspace": platform.BackspaceLabel, "delete": "Delete", "space": "Space", "tab": "Tab",
	"home": "Home", "end": "End", "pageup": "Page Up", "pagedown": "Page Down",
}

func comboLabel(c string) string {
	switch c {
	case "shift+/", "shift+?":
		return "?"
	}
	parts := strings.Split(c, "+")
	key := parts[len(parts)-1]
	mods := parts[:len(parts)-1]
	if g, ok := keyGlyphs[key]; ok {
		key = g
	} else {
		key = strings.ToUpper(key)
	}
	var b strings.Builder
	if runtime.GOOS == "darwin" {
		for _, m := range []struct{ name, glyph string }{{"ctrl", "⌃"}, {"alt", "⌥"}, {"shift", "⇧"}, {"cmd", "⌘"}} {
			if slices.Contains(mods, m.name) {
				b.WriteString(m.glyph)
			}
		}
		return b.String() + key
	}
	for _, m := range []struct{ name, word string }{{"cmd", "Super"}, {"ctrl", "Ctrl"}, {"alt", "Alt"}, {"shift", "Shift"}} {
		if slices.Contains(mods, m.name) {
			b.WriteString(m.word + "+")
		}
	}
	return b.String() + key
}

type navRow struct {
	items []int
	cols  int
}

func gridMove(rows []navRow, cur int, dir string) int {
	var flat []int
	r, c := -1, -1
	for i, row := range rows {
		for j, it := range row.items {
			flat = append(flat, it)
			if it == cur {
				r, c = i, j
			}
		}
	}
	if len(flat) == 0 {
		return cur
	}
	if r < 0 {
		if dir == "down" || dir == "right" {
			return flat[0]
		}
		return flat[len(flat)-1]
	}
	at := slices.Index(flat, cur)
	switch dir {
	case "left":
		return flat[max(0, at-1)]
	case "right":
		return flat[min(len(flat)-1, at+1)]
	}
	t := r - 1
	if dir == "down" {
		t = r + 1
	}
	if t < 0 || t >= len(rows) {
		return cur
	}
	x := (float64(c) + 0.5) / float64(max(1, rows[r].cols))
	if rows[r].cols == 1 {
		x = 0
	}
	best, dist := rows[t].items[0], 2.0
	for j, it := range rows[t].items {
		d := (float64(j)+0.5)/float64(max(1, rows[t].cols)) - x
		if d < 0 {
			d = -d
		}
		if d < dist-1e-9 {
			best, dist = it, d
		}
	}
	return best
}
