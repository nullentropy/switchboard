package main

import (
	"strings"
	"testing"
)

func TestMessageOrigin(t *testing.T) {
	a := &Agent{Meta: Meta{Parent: "dispatcher", Brief: "Find the towel."}}
	a.noteOrigins([]Queued{{Text: "Find the towel.", From: "dispatcher"}}, "Find the towel.")
	a.noteOrigins([]Queued{{Text: "Check the pockets.", From: "dispatcher"}}, "Check the pockets.")
	a.noteOrigins([]Queued{{Text: "Mostly harmless."}}, "[switchboard] Files restored.\n\nMostly harmless.")
	a.noteOrigins([]Queued{{Text: "Don't panic.", From: "dispatcher"}, {Text: "Bring a towel.", From: "dispatcher"}}, "Don't panic.\n\nBring a towel.")
	if len(a.Meta.Origins) != 3 {
		t.Errorf("stored %v, want only what the text cannot show", a.Meta.Origins)
	}
	for text, want := range map[string]string{
		"Find the towel.":                                   "dispatcher",
		"Check the pockets.":                                "dispatcher",
		"Don't panic.\n\nBring a towel.":                    "dispatcher",
		"[switchboard] Files restored.\n\nMostly harmless.": "user",
		"[switchboard] Deep Thought finished its turn.":     "switchboard",
		"Mostly harmless.":                                  "",
	} {
		if got := messageOrigin(a.Meta, text, a.saidBefore); got != want {
			t.Errorf("messageOrigin(%q) = %q, want %q", text, got, want)
		}
	}
}

func TestOriginPerMessage(t *testing.T) {
	for _, senders := range [][]string{{"dispatcher", "", "dispatcher", ""}, {"", "dispatcher", ""}} {
		a := &Agent{}
		for _, from := range senders {
			a.noteOrigins([]Queued{{Text: "Don't panic.", From: from}}, "Don't panic.")
			a.addEntry(Entry{Kind: EntryUser, Text: "Don't panic.", From: userFrom(from)})
		}
		a.Entries, a.replaying = nil, true
		for i, want := range senders {
			a.addEntry(Entry{Kind: EntryUser, Text: "Don't panic."})
			if got := a.Entries[i].From; got != want {
				t.Errorf("senders %q: after a replay message %d is from %q, want %q", senders, i+1, got, want)
			}
		}
	}
}

func TestLongOriginKeys(t *testing.T) {
	long := strings.Repeat("Share and enjoy. ", 42)
	a := &Agent{}
	a.noteOrigins([]Queued{{Text: long, From: "dispatcher"}}, long)
	for k := range a.Meta.Origins {
		if len(k) > 64 {
			t.Fatalf("a %d byte message is stored whole as the key", len(k))
		}
	}
	if got := messageOrigin(a.Meta, long, a.saidBefore); got != "dispatcher" {
		t.Fatalf("the long message reads as from %q", got)
	}
	saved := Meta{Origins: shortOrigins(map[string]string{long: "dispatcher"})}
	if got := messageOrigin(saved, long, a.saidBefore); got != "dispatcher" || len(saved.Origins) != 1 || saved.Origins[long] != "" {
		t.Fatalf("a record saved under the whole message reads as from %q after loading: %v", got, saved.Origins)
	}
}
