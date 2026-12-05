package main

import (
	"encoding/json"
	"fmt"
	"regexp"
	"slices"
	"sort"
	"strings"
)

var tokenRoles = map[string]string{
	"bg": "window background", "ink": "main text", "inkDim": "secondary text", "inkFaint": "hints and labels",
	"panel": "tiles and bars", "panelAlt": "side list and status bar", "panelInset": "inset fields",
	"edge": "strong borders", "edgeSoft": "dividers", "titlebar": "header bar",
	"control": "buttons and selected rows", "controlEdge": "button borders", "accent": "primary buttons and links",
	"stWork": "working state", "stNeed": "needs-you state", "stReady": "done state", "stFail": "failed state", "stIdle": "idle state", "stBg": "waiting on background work",
	"phThink": "activity strip: thinking", "phRead": "activity strip: reading", "phEdit": "activity strip: editing",
	"phRun": "activity strip: running commands", "phTest": "activity strip: testing", "phNone": "activity strip: nothing",
	"workBg": "working tile fill", "hover": "hover tint, usually translucent", "needBg": "needs-you card fill",
	"userBg": "your messages and the open session's row", "codeBg": "code blocks",
	"diffAdd": "added lines in diffs", "diffAddBg": "added line fill in diffs", "diffDel": "removed lines in diffs", "diffDelBg": "removed line fill in diffs",
}

var hexColor = regexp.MustCompile(`^#([0-9a-fA-F]{6}|[0-9a-fA-F]{8})$`)

var themeToolDefs = []map[string]any{
	{"name": "get_theme", "description": "Switchboard's current theme, every theme it has, and each color token of the current theme with what it paints.",
		"inputSchema": obj(map[string]any{})},
	{"name": "save_theme", "description": "Save a custom theme for Switchboard's own window and switch to it. Tokens you leave out are copied from the base theme. Colors are #rrggbb, or #rrggbbaa for translucent ones.",
		"inputSchema": obj(map[string]any{
			"name":   strProp("The theme's name. It cannot be one of the built-in themes. Saving an existing custom name replaces it."),
			"base":   strProp("The theme to copy missing tokens from. Defaults to the current theme."),
			"colors": map[string]any{"type": "object", "description": "Token name to color, for example {\"bg\": \"#002b36\"}.", "additionalProperties": map[string]any{"type": "string"}},
		}, "name", "colors")},
	{"name": "export_theme", "description": "A theme as a theme file: JSON with its name and every color token. Someone else can load it with import_theme or the Import button in Settings.",
		"inputSchema": obj(map[string]any{
			"name": strProp("The theme to export. Defaults to the current theme."),
		})},
	{"name": "import_theme", "description": "Save a theme file, the JSON export_theme returns, as a custom theme and switch to it. It follows save_theme's rules: a built-in name is refused and an existing custom name is replaced.",
		"inputSchema": obj(map[string]any{
			"theme": strProp("The theme file's JSON."),
		}, "theme")},
}

type themeFile struct {
	Name   string         `json:"name"`
	Base   string         `json:"base,omitempty"`
	Colors map[string]any `json:"colors"`
}

func buildTheme(set Settings, title, base string, colors map[string]any) (string, map[string]string, error) {
	title = strings.TrimSpace(title)
	if title == "" {
		return "", nil, fmt.Errorf("a name is required")
	}
	if slices.Contains(builtinThemes, title) {
		return "", nil, fmt.Errorf("%s is a built-in theme; pick another name", title)
	}
	if base = strings.TrimSpace(base); base == "" {
		base = set.Theme
	}
	if !slices.Contains(themeNames(set), base) {
		return "", nil, fmt.Errorf("no theme called %s", base)
	}
	out := map[string]string{}
	for k, c := range themeTokens(set, base) {
		out[k] = c
	}
	var bad []string
	for k, c := range colors {
		s, _ := c.(string)
		switch {
		case tokenRoles[k] == "":
			bad = append(bad, "unknown token "+k)
		case !hexColor.MatchString(s):
			bad = append(bad, fmt.Sprintf("%s: %q is not #rrggbb or #rrggbbaa", k, fmt.Sprint(c)))
		default:
			out[k] = strings.ToLower(s)
		}
	}
	if len(bad) > 0 {
		sort.Strings(bad)
		return "", nil, fmt.Errorf("%s", strings.Join(bad, "; "))
	}
	return title, out, nil
}

func saveTheme(h *Hub, title string, tokens map[string]string) {
	h.UpdateSettings(func(s *Settings) {
		if s.Themes == nil {
			s.Themes = map[string]map[string]string{}
		}
		s.Themes[title] = tokens
		s.Theme = title
	})
}

func exportTheme(set Settings, title string) ([]byte, error) {
	if !slices.Contains(themeNames(set), title) {
		return nil, fmt.Errorf("no theme called %s", title)
	}
	f := themeFile{Name: title, Colors: map[string]any{}}
	for k, c := range themeTokens(set, title) {
		if tokenRoles[k] != "" {
			f.Colors[k] = c
		}
	}
	return json.MarshalIndent(f, "", "  ")
}

func parseThemeFile(set Settings, data []byte) (string, map[string]string, error) {
	var f themeFile
	if err := json.Unmarshal(data, &f); err != nil {
		return "", nil, fmt.Errorf("not a theme file: %v", err)
	}
	if f.Colors == nil {
		return "", nil, fmt.Errorf("not a theme file: it has no \"colors\"")
	}
	return buildTheme(set, f.Name, f.Base, f.Colors)
}

func shareFileName(title string) string {
	name := strings.Map(func(r rune) rune {
		if strings.ContainsRune(`/\:*?"<>|`, r) || r < ' ' {
			return '-'
		}
		return r
	}, title)
	return name + ".json"
}

func (m *mcpServer) themeCall(name string, args map[string]any) (string, error) {
	set := m.hub.Settings()
	switch name {
	case "get_theme":
		cur := themeTokens(set, set.Theme)
		var keys []string
		for k := range tokenRoles {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		var tokens []map[string]string
		for _, k := range keys {
			tokens = append(tokens, map[string]string{"token": k, "color": cur[k], "paints": tokenRoles[k]})
		}
		b, _ := json.MarshalIndent(map[string]any{"current": set.Theme, "themes": themeNames(set), "tokens": tokens}, "", "  ")
		return string(b), nil
	case "save_theme":
		title, _ := args["name"].(string)
		base, _ := args["base"].(string)
		colors, _ := args["colors"].(map[string]any)
		title, out, err := buildTheme(set, title, base, colors)
		if err != nil {
			return "", err
		}
		saveTheme(m.hub, title, out)
		return fmt.Sprintf("Saved %s and switched to it. It is in Settings with the other themes.", title), nil
	case "export_theme":
		title, _ := args["name"].(string)
		if title = strings.TrimSpace(title); title == "" {
			title = set.Theme
		}
		b, err := exportTheme(set, title)
		return string(b), err
	case "import_theme":
		var data []byte
		switch t := args["theme"].(type) {
		case string:
			data = []byte(t)
		case map[string]any:
			data, _ = json.Marshal(t)
		default:
			return "", fmt.Errorf("theme is required: the JSON from export_theme")
		}
		title, out, err := parseThemeFile(set, data)
		if err != nil {
			return "", err
		}
		saveTheme(m.hub, title, out)
		return fmt.Sprintf("Imported %s and switched to it. It is in Settings with the other themes.", title), nil
	}
	return "", fmt.Errorf("unknown tool %s", name)
}
