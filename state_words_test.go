package main

import (
	"encoding/json"
	"regexp"
	"slices"
	"strings"
	"testing"
)

func listedTitles(t *testing.T, m *mcpServer, state string) []string {
	t.Helper()
	out, err := m.call("list_sessions", map[string]any{"state": state})
	if err != nil {
		t.Fatal(err)
	}
	var rows []map[string]any
	_ = json.Unmarshal([]byte(strings.SplitN(out, "\n", 2)[0]), &rows)
	var titles []string
	for _, r := range rows {
		titles = append(titles, r["title"].(string))
	}
	return titles
}

func TestTheStateFilterTakesTheNewWordsAndTheOldOnes(t *testing.T) {
	h := newHub(nil, "")
	m := &mcpServer{hub: h}
	wallSession(t, h, Meta{Title: "Arthur", Cwd: t.TempDir()}).State = Ready
	wallSession(t, h, Meta{Title: "Marvin", Cwd: t.TempDir()}).State = Stopped
	wallSession(t, h, Meta{Title: "Ford", Cwd: t.TempDir()}).State = Background
	wallSession(t, h, Meta{Title: "Zaphod", Cwd: t.TempDir()}).State = NeedsYou

	for state, want := range map[string]string{
		"Done": "Arthur", "done": "Arthur", "Ready": "Arthur",
		"Ended": "Marvin", "Stopped": "Marvin", "stopped": "Marvin",
		"Background work": "Ford", "Background": "Ford",
		"Needs you": "Zaphod",
	} {
		if got := listedTitles(t, m, state); !slices.Equal(got, []string{want}) {
			t.Errorf("state %q lists %q, want %s", state, got, want)
		}
	}
	out, _ := m.call("list_sessions", map[string]any{})
	for _, word := range []string{`"state":"Done"`, `"state":"Ended"`, `"state":"Background work"`} {
		if !strings.Contains(out, word) {
			t.Errorf("list_sessions rows have no %s: %s", word, out)
		}
	}
}

func TestRemovingASessionThatIsNotEndedSaysEnded(t *testing.T) {
	h := newHub(nil, "")
	wallSession(t, h, Meta{Title: "Deep Thought", Cwd: t.TempDir()}).State = Working
	_, err := (&mcpServer{hub: h}).call("remove_session", map[string]any{"session": "Deep Thought"})
	if err == nil || !strings.Contains(err.Error(), "only an Ended session can be removed") || strings.Contains(err.Error(), "Stopped") {
		t.Fatalf("remove_session said %v", err)
	}
}

var oldStateWord = regexp.MustCompile(`\b(Ready|Stopped)\b|\bBackground\b(?:[^ ]| [^w])`)

func TestTheDispatcherIsToldOnlyTheNewStateWords(t *testing.T) {
	texts := map[string]string{"dispatcher prompt": dispatcherPrompt}
	for _, d := range toolDefs {
		b, _ := json.Marshal(d)
		texts[d["name"].(string)] = string(b)
	}
	for name, text := range texts {
		if w := oldStateWord.FindString(text); w != "" {
			t.Errorf("%s still says %q", name, w)
		}
	}
	list := texts["list_sessions"]
	for _, w := range []string{"Done", "Ended", "Background work", "Waiting for limit", "Interrupted"} {
		if !strings.Contains(list, w) {
			t.Errorf("list_sessions does not name the state %s", w)
		}
	}
}
