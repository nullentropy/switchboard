package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestTheDispatcherSavesACustomThemeThatSurvivesARestart(t *testing.T) {
	for name, toks := range themes {
		for k := range tokenRoles {
			if toks[k] == "" {
				t.Fatalf("built-in %s has no %s", name, k)
			}
		}
	}
	path := filepath.Join(settledDir(t), "state.json")
	h := newHub(map[string]string{}, path)
	m := &mcpServer{hub: h}

	if _, err := m.call("save_theme", map[string]any{"name": "Paper", "colors": map[string]any{}}); err == nil {
		t.Fatal("overwrote a built-in theme")
	}
	_, err := m.call("save_theme", map[string]any{"name": "Magrathea", "colors": map[string]any{"bg": "#ZZZ", "glow": "#ffffff"}})
	if err == nil || !strings.Contains(err.Error(), "unknown token glow") || !strings.Contains(err.Error(), "bg:") {
		t.Fatalf("bad colours accepted: %v", err)
	}
	if _, err := m.call("save_theme", map[string]any{"name": "Magrathea", "base": "Paper", "colors": map[string]any{"bg": "#002B36"}}); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(path); err != nil {
		t.Fatal(err)
	}
	set := newHub(map[string]string{}, path).Settings()
	got := themeTokens(set, set.Theme)
	if set.Theme != "Magrathea" || got["bg"] != "#002b36" || got["ink"] != themes["Paper"]["ink"] {
		t.Fatalf("after restart theme %s bg %s ink %s", set.Theme, got["bg"], got["ink"])
	}
}

func TestAThemeFileCarriesAThemeToAnotherSwitchboard(t *testing.T) {
	src := &mcpServer{hub: newHub(map[string]string{}, filepath.Join(settledDir(t), "state.json"))}
	if _, err := src.call("save_theme", map[string]any{"name": "Magrathea", "base": "Amber", "colors": map[string]any{"bg": "#002b36", "hover": "#ffffff20"}}); err != nil {
		t.Fatal(err)
	}
	file, err := src.call("export_theme", map[string]any{"name": "Magrathea"})
	if err != nil {
		t.Fatal(err)
	}

	path := filepath.Join(settledDir(t), "state.json")
	dst := &mcpServer{hub: newHub(map[string]string{}, path)}
	if _, err := dst.call("import_theme", map[string]any{"theme": file}); err != nil {
		t.Fatal(err)
	}
	want := themeTokens(src.hub.Settings(), "Magrathea")
	set := newHub(map[string]string{}, path).Settings()
	got := themeTokens(set, "Magrathea")
	if set.Theme != "Magrathea" || len(got) != len(tokenRoles) {
		t.Fatalf("imported theme %s with %d tokens", set.Theme, len(got))
	}
	for k := range tokenRoles {
		if got[k] != want[k] {
			t.Fatalf("%s is %s after import, %s before", k, got[k], want[k])
		}
	}

	if _, err := dst.call("import_theme", map[string]any{"theme": `{"name": "Magrathea", "base": "Paper", "font": "Iosevka", "colors": {"bg": "#FFFFFF"}}`}); err != nil {
		t.Fatal(err)
	}
	got = themeTokens(dst.hub.Settings(), "Magrathea")
	if got["bg"] != "#ffffff" || got["ink"] != themes["Paper"]["ink"] {
		t.Fatalf("replacing a custom theme left bg %s ink %s", got["bg"], got["ink"])
	}
}

func TestABadThemeFileIsRefused(t *testing.T) {
	set := Settings{Theme: "Graphite"}
	for file, want := range map[string]string{
		`{"name": "Marvin", "colours": {"bg": "#123456"}}`: `not a theme file: it has no "colors"`,
		`{"name": "Marvin"}`:              `not a theme file: it has no "colors"`,
		`{"name": "Marvin", "colors": {}`: "not a theme file",
	} {
		if _, _, err := parseThemeFile(set, []byte(file)); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%s: got %v, want %q", file, err, want)
		}
	}
}
