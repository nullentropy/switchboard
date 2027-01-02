package driver

import "testing"

func TestGeminiPreferences(t *testing.T) {
	d := new(Gemini)
	for _, turn := range []struct {
		intro, text string
		active      bool
	}{
		{"Pack a towel", "Arthur", true},
		{"", "Ford\n\nZaphod", true},
		{geminiNoPreferences, "", false},
		{"", "Magrathea", false},
	} {
		raw := turn.text
		if turn.intro != "" {
			raw = geminiIntro + turn.intro + geminiIntroEnd + "\n\n" + raw
		}
		if got := d.replayText(raw); got != turn.text || d.hadPreferences != turn.active {
			t.Fatalf("replayed %q with preferences %t", got, d.hadPreferences)
		}
	}
}
