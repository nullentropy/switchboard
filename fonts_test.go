package main

import (
	"slices"
	"testing"

	caution "github.com/nullentropy/caution"
)

func TestFontLists(t *testing.T) {
	ui, code := fontLists([]caution.InstalledFont{
		{Family: "Zed Sans"},
		{Family: "able Mono"},
		{Family: "able Mono", Mono: true},
		{Family: ".SF NS"},
		{Family: "Inter"},
	})
	if !slices.Equal(ui, []string{"Inter", "able Mono", "Zed Sans"}) {
		t.Fatalf("ui = %q", ui)
	}
	if !slices.Equal(code, []string{"JetBrains Mono", "able Mono"}) {
		t.Fatalf("code = %q", code)
	}
}

func TestZoomSteps(t *testing.T) {
	for _, c := range []struct {
		cur  float64
		dir  int
		want float64
	}{{1, 1, 1.1}, {1, -1, 0.9}, {2, 1, 2}, {0.5, -1, 0.5}, {1.3, -1, 1.25}, {1.75, 0, 1}} {
		if got := nextZoom(c.cur, c.dir); got != c.want {
			t.Errorf("nextZoom(%v, %d) = %v, want %v", c.cur, c.dir, got, c.want)
		}
	}
}

func TestTextScales(t *testing.T) {
	ui, mono := textScales(Settings{UIFontSize: 26, CodeFontSize: 18})
	if ui != float64(maxFontSize)/uiSizeDefault || ui*mono != 1.5 {
		t.Fatalf("scales = %v, %v", ui, mono)
	}
	if ui, mono := textScales(Settings{}); ui != 1 || mono != 1 {
		t.Fatalf("default scales = %v, %v", ui, mono)
	}
}
