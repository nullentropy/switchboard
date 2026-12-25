package main

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"image"
	"image/png"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"switchboard/driver"
	"testing"
	"time"
)

func TestTrimLines(t *testing.T) {
	long := strings.Repeat("towel ", 400000)
	for _, c := range []struct {
		in           string
		lines, chars int
		want         string
	}{
		{"don't\npanic\n\n  ", 12, 1200, "don't\npanic"},
		{"so\nlong\nand\nthanks", 2, 1200, "so\nlong\n…"},
		{"42\tis\tthe answer", 12, 1200, "42      is      the answer"},
		{"Zaphod Beeblebrox", 12, 6, "Zaphod\n…"},
		{"Slartibartfaß’s fjords", 12, 15, "Slartibartfaß’s\n…"},
		{"a\xffb", 12, 1200, "a\xffb"},
		{"a\xffbcd", 12, 3, "a\uFFFDb\n…"},
		{long, 12, 12, "towel towel \n…"},
		{"", 12, 1200, ""},
	} {
		if got := trimLines(c.in, c.lines, c.chars); got != c.want {
			t.Errorf("trimLines(%.40q, %d, %d) = %q, want %q", c.in, c.lines, c.chars, got, c.want)
		}
	}
}

func towelPNG(t *testing.T) string {
	t.Helper()
	var b bytes.Buffer
	if err := png.Encode(&b, image.NewRGBA(image.Rect(0, 0, 2, 2))); err != nil {
		t.Fatal(err)
	}
	return base64.StdEncoding.EncodeToString(b.Bytes())
}

func guideTranscript(t *testing.T) string {
	t.Helper()
	return strings.Join([]string{
		`{"parentUuid":null,"isSidechain":false,"type":"user","message":{"role":"user","content":"Where is my towel?"},"uuid":"u1","timestamp":"2042-05-11T10:00:00.000Z"}`,
		`{"isSidechain":false,"message":{"id":"m1","role":"assistant","content":[{"type":"thinking","thinking":"Towels.","signature":"c2ln"},{"type":"text","text":"Looking."},{"type":"tool_use","id":"toolu_1","name":"Bash","input":{"command":"ls /heart-of-gold","description":"List the ship"}}],"usage":{"input_tokens":40,"cache_creation_input_tokens":1,"cache_read_input_tokens":1,"output_tokens":7}},"type":"assistant","timestamp":"2042-05-11T10:00:01.000Z"}`,
		`{"type":"user","message":{"role":"user","content":[{"type":"tool_result","tool_use_id":"toolu_1","content":[{"type":"text","text":"towel\nbabel fish"},{"type":"image","source":{"type":"base64","media_type":"image/png","data":"aGVsbG8="}}]}]},"toolUseResult":{"stdout":"towel\nbabel fish","file":{"base64":"aGVsbG8="}},"timestamp":"2042-05-11T10:00:02.000Z"}`,
		`{"type":"assistant","message":{"content":[{"type":"tool_use","id":"toolu_2","name":"Edit","input":{"file_path":"/heart-of-gold/guide.txt","old_string":"Harmless","new_string":"Mostly harmless"}}]},"timestamp":"2042-05-11T10:00:03.000Z"}`,
		`{"type":"user","message":{"content":[{"type":"tool_result","tool_use_id":"toolu_2","content":"The file was updated"}]},"toolUseResult":{"filePath":"/heart-of-gold/guide.txt","originalFile":"Harmless\n","structuredPatch":[{"oldStart":1,"oldLines":1,"newStart":1,"newLines":1,"lines":["-Harmless","+Mostly harmless"]}]},"timestamp":"2042-05-11T10:00:04.000Z"}`,
		`{"isSidechain":true,"type":"user","message":{"content":"from a helper"},"timestamp":"2042-05-11T10:00:05.000Z"}`,
		`{"type":"api-request","timestamp":"2042-05-11T10:00:06.000Z","params":{"betas":["improbability"]}}`,
		`{"type":"system","subtype":"compact_boundary","compactMetadata":{"trigger":"manual","preTokens":27259,"postTokens":10721}}`,
		`{"type":"system","subtype":"turn_duration","durationMs":42}`,
		`{"type":"attachment","attachment":{"type":"queued_command","commandMode":"prompt","prompt":"And the babel fish?"},"timestamp":"2042-05-11T10:00:07.000Z"}`,
		`{"type":"attachment","attachment":{"type":"hook_success","rendered":[{"content":"ok"}]},"timestamp":"2042-05-11T10:00:08.000Z"}`,
		`{"type":"user","message":{"content":"cut off`,
		`{"type":"user","message":{"content":"written twice"}}{"type":"user"}`,
		`{"type":"user","isMeta":true,"message":{"content":"a note to the model"}}`,
		`{"type":"user","origin":{"kind":"peer","name":"Marvin","body":"Life."},"message":{"content":"from Marvin"}}`,
		`{"type":"user","message":{"content":[{"type":"text","text":"See this"},{"type":"image","source":{"type":"base64","media_type":"image/png","data":"` + towelPNG(t) + `"}}]},"timestamp":"2042-05-11T10:00:09.000Z"}`,
		`{"type":"last-prompt","timestamp":"2042-05-11T10:00:10.000Z"}`,
	}, "\n") + "\n"
}

func decodedInFull(a *Agent, transcript string, until time.Time) {
	a.replaying = true
	defer func() { a.replaying = false }()
	for _, line := range strings.Split(transcript, "\n") {
		var m map[string]any
		if json.Unmarshal([]byte(line), &m) != nil {
			continue
		}
		if side, _ := m["isSidechain"].(bool); side {
			continue
		}
		if at, ok := lineTime(m); ok {
			if !until.IsZero() && !at.Before(until) {
				break
			}
			a.lastAt = at
		}
		n := len(a.Entries)
		driver.ClaudeReplayLine(a, m)
		for i := n; i < len(a.Entries); i++ {
			a.Entries[i].At = a.lastAt
		}
	}
	a.State, a.Activity = Ended, ""
}

func TestTranscriptReplay(t *testing.T) {
	h := testHub(t, nil, "")
	transcript := guideTranscript(t)
	for _, until := range []time.Time{{}, time.Date(2042, 5, 11, 10, 0, 4, 0, time.UTC)} {
		meta := Meta{ID: "deep-thought", Title: "Deep Thought", Cwd: "/heart-of-gold", Mode: "default"}
		a, full := newAgent(h, meta), newAgent(h, meta)
		a.Replay(driver.ReadTranscript(strings.NewReader(transcript), until))
		decodedInFull(full, transcript, until)
		if !reflect.DeepEqual(a.Entries, full.Entries) || !a.lastAt.Equal(full.lastAt) || a.ctxUsed != full.ctxUsed || !reflect.DeepEqual(a.files.claims, full.files.claims) {
			t.Fatalf("until %v: the replay differs from one that decodes every field\n got %+v\nwant %+v", until, a.Entries, full.Entries)
		}
		if !until.IsZero() {
			if n := len(a.Entries); n != 4 {
				t.Fatalf("a replay cut off at %v kept %d entries, want 4", until, n)
			}
			continue
		}
		s := a.Snapshot()
		if u := userTexts(s); !slices.Equal(u, []string{"Where is my towel?", "And the babel fish?", "See this"}) {
			t.Fatalf("user messages %q", u)
		}
		var bash, edit, see Entry
		var notes []string
		for _, e := range s.Entries {
			switch {
			case e.Tool == "Bash":
				bash = e
			case e.Tool == "Edit":
				edit = e
			case e.Text == "See this":
				see = e
			case e.Kind == EntryNote:
				notes = append(notes, e.Text)
			}
		}
		if bash.Detail != "towel\nbabel fish" || !bash.At.Equal(time.Date(2042, 5, 11, 10, 0, 1, 0, time.UTC)) {
			t.Fatalf("the command's output %q at %v", bash.Detail, bash.At)
		}
		if len(edit.Diff) != 1 || len(see.Images) != 1 {
			t.Fatalf("the edit has %d diffs and the pasted message %d images, want 1 and 1", len(edit.Diff), len(see.Images))
		}
		if !slices.Equal(notes, []string{"Compacted the conversation from 27k to 10k tokens"}) {
			t.Fatalf("notes %q", notes)
		}
		if want := time.Date(2042, 5, 11, 10, 0, 10, 0, time.UTC); !a.lastAt.Equal(want) {
			t.Fatalf("last activity %v, want %v", a.lastAt, want)
		}
	}
}

func savedSession(t *testing.T, transcript string) (state string, meta Meta) {
	t.Helper()
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("CLAUDE_CONFIG_DIR", "")
	cwd, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	state = filepath.Join(t.TempDir(), "state.json")
	h := testHub(t, nil, state)
	a := wallSession(t, h, Meta{Title: "Deep Thought", Cwd: cwd, Mode: "default", Launched: true, Last: "done"})
	h.saveNow()
	h.Close()
	dir := claudeProjectDirIn(filepath.Join(home, ".claude"), cwd)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, a.Meta.ID+".jsonl"), []byte(transcript), 0o644); err != nil {
		t.Fatal(err)
	}
	return state, a.Meta
}

const answerLine = `{"type":"user","message":{"role":"user","content":"What is the answer?"}}` + "\n"

func TestHistoryLoadsAfterStart(t *testing.T) {
	state, _ := savedSession(t, answerLine)
	h := testHub(t, nil, state)
	a := byTitle(t, h, "Deep Thought")
	h.loading.Wait()
	if s := a.Snapshot(); !slices.Equal(userTexts(s), []string{"What is the answer?"}) || s.State != Done {
		t.Fatalf("after the load: %q in state %v", userTexts(s), s.State)
	}
}

func TestHistoryComesBeforeNewEntries(t *testing.T) {
	_, meta := savedSession(t, answerLine)
	h := testHub(t, nil, "")
	a := newAgent(h, meta)
	a.mu.Lock()
	a.historyDue = true
	a.State = Working
	a.addEntry(Entry{Kind: EntryUser, Text: "And the question?"})
	st := a.State
	a.mu.Unlock()
	h.lateHistory(a)
	if u := userTexts(a.Snapshot()); !slices.Equal(u, []string{"What is the answer?", "And the question?"}) || st != Working {
		t.Fatalf("messages %q in state %v, want the saved one first and the session still working", u, st)
	}
}
