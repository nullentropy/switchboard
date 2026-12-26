package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"slices"
	"strings"
	"time"

	"switchboard/opmem"
)

const setupKind = "setup"

const (
	grpAppearance = "Appearance"
	grpAnimations = "Animations"
	grpInterfaces = "Interfaces"
	grpKeys       = "Fonts and shortcuts"
	grpGeneral    = "General"
	grpOperators  = "Operators"
	grpScripts    = "Scripts"
	grpHosts      = "Hosts"
)

var setupGroups = []string{grpAppearance, grpAnimations, grpInterfaces, grpKeys, grpGeneral, grpOperators, grpScripts, grpHosts}

type setupFile struct {
	Switchboard string            `json:"switchboard"`
	Appearance  *setupAppearance  `json:"appearance,omitempty"`
	Animations  *setupAnimations  `json:"animations,omitempty"`
	Interfaces  *setupInterfaces  `json:"interfaces,omitempty"`
	Keys        *setupKeys        `json:"fontsAndShortcuts,omitempty"`
	General     *setupGeneral     `json:"general,omitempty"`
	Operators   []setupOperator   `json:"operators,omitempty"`
	Scripts     map[string]string `json:"scripts,omitempty"`
	Hosts       []setupHost       `json:"hosts,omitempty"`
}

type setupAppearance struct {
	Theme  string                       `json:"theme"`
	Themes map[string]map[string]string `json:"themes,omitempty"`
	Looks  map[string]themeLook         `json:"looks,omitempty"`
}

type setupAnimations struct {
	Sprites map[string]SpriteDef `json:"sprites,omitempty"`
	Off     []string             `json:"off,omitempty"`
}

type setupInterfaces struct {
	Current string                     `json:"current"`
	Layouts map[string]json.RawMessage `json:"layouts,omitempty"`
}

type setupKeys struct {
	UIFont    string              `json:"uiFont"`
	CodeFont  string              `json:"codeFont"`
	Shortcuts map[string][]string `json:"shortcuts,omitempty"`
}

type setupGeneral struct {
	Sounds       bool     `json:"sounds"`
	Mode         string   `json:"mode"`
	Model        string   `json:"model"`
	Effort       string   `json:"effort"`
	Provider     string   `json:"provider"`
	UpdatesOff   bool     `json:"updatesOff"`
	MenuBar      bool     `json:"menuBar"`
	IdleOff      bool     `json:"idleOff"`
	Chrome       bool     `json:"chrome"`
	NotifyOff    []string `json:"notifyOff"`
	Finish       bool     `json:"finish"`
	SessionCap   int      `json:"sessionCap"`
	NoSessionCap bool     `json:"noSessionCap"`
	GoalCapUSD   float64  `json:"goalCapUSD"`
	CleanUp      string   `json:"cleanUp"`
	Worktrees    string   `json:"worktrees"`
}

type setupOperator struct {
	Operator
	Memory []setupMemory `json:"memory,omitempty"`
}

type setupMemory struct {
	ID      string    `json:"id"`
	Scope   string    `json:"scope"`
	Repo    string    `json:"repo,omitempty"`
	Created time.Time `json:"created"`
	Updated time.Time `json:"updated"`
	Body    string    `json:"body"`
}

type setupHost struct {
	Name           string `json:"name"`
	Kind           string `json:"kind"`
	Preset         string `json:"preset,omitempty"`
	Cap            int    `json:"cap,omitempty"`
	NormalPriority bool   `json:"normalPriority,omitempty"`
	Placeable      bool   `json:"placeable,omitempty"`
	StopOnQuit     bool   `json:"stopOnQuit,omitempty"`
	PlainSSH       bool   `json:"plainSSH,omitempty"`
	IdleMinutes    int    `json:"idleMinutes,omitempty"`
	QuietHours     int    `json:"quietHours,omitempty"`
}

func (g setupGeneral) of(s Settings) setupGeneral {
	return setupGeneral{s.Sounds, s.Mode, s.Model, s.Effort, s.Provider, s.UpdatesOff, s.MenuBar, s.IdleOff, s.Chrome,
		slices.Clone(s.NotifyOff), s.Finish, s.SessionCap, s.NoSessionCap, s.GoalCapUSD, s.CleanUp, s.Worktrees}
}

func (g setupGeneral) onto(s *Settings) {
	s.Sounds, s.Mode, s.Model, s.Effort, s.Provider = g.Sounds, g.Mode, g.Model, g.Effort, g.Provider
	s.UpdatesOff, s.MenuBar, s.IdleOff, s.Chrome = g.UpdatesOff, g.MenuBar, g.IdleOff, g.Chrome
	s.NotifyOff, s.Finish, s.SessionCap, s.NoSessionCap = slices.Clone(g.NotifyOff), g.Finish, g.SessionCap, g.NoSessionCap
	s.GoalCapUSD, s.CleanUp, s.Worktrees = g.GoalCapUSD, g.CleanUp, g.Worktrees
}

func hostOf(c HostConfig) setupHost {
	return setupHost{c.Name, c.Kind, c.Preset, c.Cap, c.NormalPriority, c.Placeable, c.StopOnQuit, c.PlainSSH, c.IdleMinutes, c.QuietHours}
}

func (h setupHost) onto(c *HostConfig) {
	c.Cap, c.NormalPriority, c.Placeable, c.StopOnQuit = h.Cap, h.NormalPriority, h.Placeable, h.StopOnQuit
	c.PlainSSH, c.IdleMinutes, c.QuietHours = h.PlainSSH, h.IdleMinutes, h.QuietHours
}

func movableMemory(e opmem.Entry) bool {
	return e.Scope != opmem.Repo || (e.Repo != "" && !strings.ContainsAny(e.Repo, `:\`) && !strings.HasPrefix(e.Repo, "/"))
}

func buildSetup(set Settings, scripts map[string]string, memory func(id string) []opmem.Entry) setupFile {
	f := setupFile{Switchboard: setupKind}
	f.Appearance = &setupAppearance{Theme: set.Theme, Themes: maps.Clone(set.Themes), Looks: maps.Clone(set.ThemeLooks)}
	f.Animations = &setupAnimations{Sprites: maps.Clone(set.Sprites), Off: slices.Clone(set.SpritesOff)}
	f.Interfaces = &setupInterfaces{Current: set.Interface, Layouts: maps.Clone(set.Interfaces)}
	f.Keys = &setupKeys{UIFont: set.UIFont, CodeFont: set.CodeFont, Shortcuts: maps.Clone(set.Keys)}
	g := setupGeneral{}.of(set)
	f.General = &g
	for _, o := range set.Operators {
		so := setupOperator{Operator: o}
		if memory != nil {
			for _, e := range memory(o.ID) {
				if movableMemory(e) {
					so.Memory = append(so.Memory, setupMemory{e.ID, e.Scope, e.Repo, e.Created, e.Updated, e.Body})
				}
			}
		}
		f.Operators = append(f.Operators, so)
	}
	f.Scripts = maps.Clone(scripts)
	for _, c := range set.Hosts {
		f.Hosts = append(f.Hosts, hostOf(c))
	}
	return f
}

func parseSetup(data []byte) (setupFile, error) {
	var f setupFile
	if err := json.Unmarshal(data, &f); err != nil {
		return f, fmt.Errorf("not a setup file: %v", err)
	}
	if f.Switchboard != setupKind {
		return f, errors.New("not a setup file")
	}
	for name, src := range f.Scripts {
		if !validScriptName(name) {
			return f, fmt.Errorf("the setup has a script with a bad name: %s", name)
		}
		if len(src) > scriptMaxBytes {
			return f, fmt.Errorf("%s is larger than %d KB", name, scriptMaxBytes>>10)
		}
	}
	return f, nil
}

var scriptBase = regexp.MustCompile(`^[A-Za-z0-9_][A-Za-z0-9_.-]*\.clj$`)

func validScriptName(name string) bool {
	if name == scriptInit {
		return true
	}
	base, ok := strings.CutPrefix(name, scriptDir+"/")
	return ok && scriptBase.MatchString(base)
}

type setupPlan map[string][]string

func (p setupPlan) add(group, format string, args ...any) {
	p[group] = append(p[group], fmt.Sprintf(format, args...))
}

func addOrReplace(p setupPlan, group, noun, name string, had bool) {
	if had {
		p.add(group, "Replace %s %s", noun, name)
	} else {
		p.add(group, "Add %s %s", noun, name)
	}
}

func mergeSetup(s *Settings, f setupFile, on func(string) bool) (setupPlan, map[string]string) {
	p := setupPlan{}
	if a := f.Appearance; a != nil && on(grpAppearance) {
		s.Themes, s.ThemeLooks = maps.Clone(s.Themes), maps.Clone(s.ThemeLooks)
		for _, name := range sortedKeys(a.Themes) {
			old, had := s.Themes[name]
			if had && maps.Equal(old, a.Themes[name]) && reflect.DeepEqual(s.ThemeLooks[name], a.Looks[name]) {
				continue
			}
			addOrReplace(p, grpAppearance, "theme", name, had)
			if s.Themes == nil {
				s.Themes = map[string]map[string]string{}
			}
			s.Themes[name] = a.Themes[name]
			if look, ok := a.Looks[name]; ok && !look.empty() {
				if s.ThemeLooks == nil {
					s.ThemeLooks = map[string]themeLook{}
				}
				s.ThemeLooks[name] = look
			} else {
				delete(s.ThemeLooks, name)
			}
		}
		if a.Theme != "" && a.Theme != s.Theme && slices.Contains(themeNames(*s), a.Theme) {
			p.add(grpAppearance, "Use theme %s", a.Theme)
			s.Theme = a.Theme
		}
	}
	if a := f.Animations; a != nil && on(grpAnimations) {
		s.Sprites = maps.Clone(s.Sprites)
		for _, name := range sortedKeys(a.Sprites) {
			old, had := s.Sprites[name]
			if had && reflect.DeepEqual(old, a.Sprites[name]) {
				continue
			}
			addOrReplace(p, grpAnimations, "animation", name, had)
			if s.Sprites == nil {
				s.Sprites = map[string]SpriteDef{}
			}
			s.Sprites[name] = a.Sprites[name]
		}
		known := spriteNames(Settings{Sprites: a.Sprites})
		for _, name := range known {
			off := slices.Contains(a.Off, name)
			if off == slices.Contains(s.SpritesOff, name) {
				continue
			}
			if setSpriteOn(s, name, !off) {
				p.add(grpAnimations, "%s %s", map[bool]string{true: "Turn off", false: "Turn on"}[off], name)
			}
		}
	}
	if u := f.Interfaces; u != nil && on(grpInterfaces) {
		s.Interfaces = maps.Clone(s.Interfaces)
		for _, name := range sortedKeys(u.Layouts) {
			old, had := s.Interfaces[name]
			if had && string(old) == string(u.Layouts[name]) {
				continue
			}
			addOrReplace(p, grpInterfaces, "interface", name, had)
			if s.Interfaces == nil {
				s.Interfaces = map[string]json.RawMessage{}
			}
			s.Interfaces[name] = u.Layouts[name]
		}
		if u.Current != s.Interface && (u.Current == "" || s.Interfaces[u.Current] != nil) {
			if u.Current == "" {
				p.add(grpInterfaces, "Use the built-in layout")
			} else {
				p.add(grpInterfaces, "Use interface %s", u.Current)
			}
			s.Interface = u.Current
		}
	}
	if k := f.Keys; k != nil && on(grpKeys) {
		if k.UIFont != s.UIFont {
			p.add(grpKeys, "Interface font: %s", cmpOr(k.UIFont, "System"))
			s.UIFont = k.UIFont
		}
		if k.CodeFont != s.CodeFont {
			p.add(grpKeys, "Code font: %s", cmpOr(k.CodeFont, "System"))
			s.CodeFont = k.CodeFont
		}
		s.Keys = maps.Clone(s.Keys)
		titles := map[string]string{}
		for _, a := range keyTable() {
			if !a.fixed {
				titles[a.id] = a.title
			}
		}
		for _, id := range sortedKeys(k.Shortcuts) {
			title, ok := titles[id]
			if !ok || slices.Equal(s.Keys[id], k.Shortcuts[id]) {
				continue
			}
			var labels []string
			for _, c := range k.Shortcuts[id] {
				labels = append(labels, comboLabel(normCombo(c)))
			}
			p.add(grpKeys, "%s, %s", title, cmpOr(strings.Join(labels, " or "), "no shortcut"))
			if s.Keys == nil {
				s.Keys = map[string][]string{}
			}
			s.Keys[id] = slices.Clone(k.Shortcuts[id])
		}
	}
	if g := f.General; g != nil && on(grpGeneral) {
		before := setupGeneral{}.of(*s)
		bv, gv := reflect.ValueOf(before), reflect.ValueOf(*g)
		for i := range bv.NumField() {
			if !reflect.DeepEqual(bv.Field(i).Interface(), gv.Field(i).Interface()) {
				p.add(grpGeneral, "%s", generalLabel(bv.Type().Field(i).Name, gv.Field(i).Interface()))
			}
		}
		g.onto(s)
	}
	if on(grpHosts) {
		s.Hosts = slices.Clone(s.Hosts)
		for _, h := range f.Hosts {
			if h.Name == "" || h.Name == cloudHost || strings.EqualFold(h.Name, hostLabel("")) {
				continue
			}
			i := slices.IndexFunc(s.Hosts, func(c HostConfig) bool { return c.Name == h.Name })
			if i < 0 {
				s.Hosts = append(s.Hosts, HostConfig{Name: h.Name, Kind: h.Kind, Preset: h.Preset})
				h.onto(&s.Hosts[len(s.Hosts)-1])
				p.add(grpHosts, "Add host %s", h.Name)
				continue
			}
			c := s.Hosts[i]
			h.onto(&c)
			if !reflect.DeepEqual(c, s.Hosts[i]) {
				s.Hosts[i] = c
				p.add(grpHosts, "Update host %s", h.Name)
			}
		}
	}
	ids := map[string]string{}
	if on(grpOperators) {
		s.Operators = slices.Clone(s.Operators)
		for _, fo := range f.Operators {
			o := fo.Operator
			if strings.TrimSpace(o.Name) == "" || o.ID == "" {
				continue
			}
			i := slices.IndexFunc(s.Operators, func(x Operator) bool { return x.ID == o.ID })
			if i < 0 {
				i = slices.IndexFunc(s.Operators, func(x Operator) bool {
					return strings.EqualFold(strings.TrimSpace(x.Name), strings.TrimSpace(o.Name))
				})
			}
			if i >= 0 {
				o.ID, o.Created = s.Operators[i].ID, s.Operators[i].Created
			}
			if o.Host != "" && o.Host != cloudHost {
				if _, ok := s.host(o.Host); !ok {
					o.Host = ""
				}
			}
			if o.Account != "" && o.Account != defaultAccount {
				if _, ok := s.account(o.Host, o.Account); !ok {
					o.Account = ""
				}
			}
			ids[fo.ID] = o.ID
			if i >= 0 && reflect.DeepEqual(s.Operators[i], o) {
				continue
			}
			addOrReplace(p, grpOperators, "operator", o.Name, i >= 0)
			if i >= 0 {
				s.Operators[i] = o
			} else {
				s.Operators = append(s.Operators, o)
			}
		}
	}
	return p, ids
}

var generalLabels = map[string]string{
	"Sounds": "Sound when a session needs you", "Mode": "Default mode", "Model": "Default model",
	"Effort": "Default effort", "Provider": "Default provider", "UpdatesOff": "Update automatically",
	"MenuBar": "Menu bar", "IdleOff": "Idle animations", "Chrome": "Let Claude sessions use Chrome",
	"NotifyOff": "Notifications", "Finish": "Pull requests and merges", "SessionCap": "Sessions at once",
	"NoSessionCap": "No limit on sessions at once", "GoalCapUSD": "Spending limit per goal",
	"CleanUp": "Finished sessions", "Worktrees": "Worktrees",
}

func generalLabel(field string, v any) string {
	label := generalLabels[field]
	flip := field == "UpdatesOff" || field == "IdleOff"
	switch x := v.(type) {
	case bool:
		return label + ": " + map[bool]string{true: "on", false: "off"}[x != flip]
	case []string:
		if field == "NotifyOff" {
			var on []string
			for _, e := range notifyEvents {
				if !slices.Contains(x, e.key) {
					on = append(on, strings.ToLower(e.label))
				}
			}
			if len(on) == 0 {
				return label + ": none"
			}
			return label + ": " + strings.Join(on, ", ")
		}
	case string:
		if field == "CleanUp" {
			return label + ": " + map[bool]string{true: "Remove", false: "Archive"}[x == "remove"]
		}
		return label + ": " + cmpOr(x, "default")
	case int:
		if x == 0 {
			return label + ": default"
		}
	case float64:
		if x == 0 {
			return label + ": none"
		}
		return fmt.Sprintf("%s: $%.2f", label, x)
	}
	return fmt.Sprintf("%s: %v", label, v)
}

func sortedKeys[V any](m map[string]V) []string {
	return slices.Sorted(maps.Keys(m))
}

func planFiles(p setupPlan, f setupFile, on func(string) bool, ids map[string]string, scriptDirPath string, memory func(id string) []opmem.Entry) {
	if on(grpScripts) {
		for _, name := range sortedKeys(f.Scripts) {
			old, err := os.ReadFile(filepath.Join(scriptDirPath, filepath.FromSlash(name)))
			if err == nil && string(old) == f.Scripts[name] {
				continue
			}
			addOrReplace(p, grpScripts, "script", name, err == nil)
		}
	}
	if on(grpOperators) && memory != nil {
		for _, fo := range f.Operators {
			id, ok := ids[fo.ID]
			if !ok || len(fo.Memory) == 0 {
				continue
			}
			have := map[string]string{}
			for _, e := range memory(id) {
				have[e.ID] = e.Body
			}
			n := 0
			for _, m := range fo.Memory {
				if body, ok := have[m.ID]; !ok || body != strings.TrimSpace(m.Body) {
					n++
				}
			}
			switch {
			case n == 1:
				p.add(grpOperators, "1 memory note for %s", fo.Name)
			case n > 1:
				p.add(grpOperators, "%d memory notes for %s", n, fo.Name)
			}
		}
	}
}

func (h *Hub) scriptsDir() string {
	if h.scripts == nil {
		return ""
	}
	return h.scripts.dir
}

func operatorEntries(id string) []opmem.Entry {
	es, _ := operatorStore(id).Entries()
	return es
}

func exportSetup(h *Hub, memory bool) ([]byte, error) {
	scripts := map[string]string{}
	if h.scripts != nil && h.scripts.dir != "" {
		files, _, err := h.scripts.readFiles()
		if err != nil {
			return nil, err
		}
		for _, f := range files {
			scripts[f.name] = f.text
		}
	}
	var mem func(string) []opmem.Entry
	if memory {
		mem = operatorEntries
	}
	return json.MarshalIndent(buildSetup(h.Settings(), scripts, mem), "", "  ")
}

func previewSetup(h *Hub, f setupFile) setupPlan {
	set := h.Settings()
	p, ids := mergeSetup(&set, f, func(string) bool { return true })
	planFiles(p, f, func(string) bool { return true }, ids, h.scriptsDir(), operatorEntries)
	return p
}

func applySetup(h *Hub, f setupFile, on func(string) bool) error {
	var ids map[string]string
	h.UpdateSettings(func(s *Settings) { _, ids = mergeSetup(s, f, on) })
	var errs []error
	if on(grpOperators) {
		for _, fo := range f.Operators {
			id, ok := ids[fo.ID]
			if !ok {
				continue
			}
			store := operatorStore(id)
			for _, m := range fo.Memory {
				e := opmem.Entry{ID: m.ID, Scope: m.Scope, Repo: m.Repo, Created: m.Created, Updated: m.Updated, Body: m.Body}
				if !movableMemory(e) {
					continue
				}
				if err := store.Import(e); err != nil {
					errs = append(errs, fmt.Errorf("%s: %v", fo.Name, err))
				}
			}
		}
	}
	if on(grpScripts) && len(f.Scripts) > 0 {
		dir := h.scriptsDir()
		if dir == "" {
			return errors.Join(append(errs, errors.New("scripts have no folder on this computer"))...)
		}
		for _, name := range sortedKeys(f.Scripts) {
			if !validScriptName(name) {
				continue
			}
			path := filepath.Join(dir, filepath.FromSlash(name))
			if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
				errs = append(errs, err)
				continue
			}
			if err := os.WriteFile(path, []byte(f.Scripts[name]), 0o600); err != nil {
				errs = append(errs, err)
			}
		}
		h.scriptsChanged()
	}
	return errors.Join(errs...)
}

func (h *Hub) scriptsChanged() {
	sh := h.scripts
	if sh == nil || sh.dir == "" {
		return
	}
	if sh.work != nil {
		sh.poll()
		return
	}
	sh.mu.Lock()
	off := sh.off
	sh.mu.Unlock()
	if off == "" {
		sh.start()
	}
}
