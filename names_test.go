package main

import (
	"testing"
)

func TestPickingAFileReplacesOnlyTheMentionAtTheCaret(t *testing.T) {
	files := []string{"docs/towel.md", "web/src/Towel.tsx", "web/src/app.tsx", "README.md"}
	got := rankFiles(files, "tow", 8)
	if len(got) != 2 || got[0] != "docs/towel.md" {
		t.Fatalf("ranked %v", got)
	}
	value := "look at @Tow and fix it"
	caret := len([]rune("look at @Tow"))
	if out := insertMention(value, caret, "web/src/Towel.tsx"); out != "look at @web/src/Towel.tsx and fix it" {
		t.Fatalf("got %q", out)
	}
	if _, _, ok := mentionToken("mail arthur@example.example", -1); ok {
		t.Fatal("an email address is not a mention")
	}
}

func TestMarvinsHighlightGoesRoundTheSuggestionsBothWays(t *testing.T) {
	for _, c := range []struct{ i, d, n, want int }{
		{0, 1, 3, 1},
		{2, 1, 3, 0},
		{0, -1, 3, 2},
		{1, -1, 3, 0},
		{0, 1, 1, 0},
		{0, -1, 0, 0},
	} {
		if got := stepIndex(c.i, c.d, c.n); got != c.want {
			t.Errorf("stepIndex(%d, %d, %d) = %d; want %d", c.i, c.d, c.n, got, c.want)
		}
	}
}
