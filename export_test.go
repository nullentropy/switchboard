package main

import (
	"testing"

	"switchboard/repo"
)

func TestTranscriptMarkdown(t *testing.T) {
	s := Snapshot{Status: Status{Meta: Meta{Title: "Fix the flaky test"}}, Entries: []Entry{
		{Kind: EntryUser, Text: "Fix TestWall"},
		{Kind: EntryTool, Tool: "Read", Text: "wall.go", Detail: "package main"},
		{Kind: EntryTool, Tool: "Edit", Text: "wall.go", Diff: []repo.FileDiff{{Path: "wall.go", Added: 12, Deleted: 3}}},
		{Kind: EntryTool, Tool: "Bash", Text: "go test ./x", Failed: true},
		{Kind: EntryAssistant, Text: "It waits on the hub now."},
	}}
	want := "# Fix the flaky test\n\n## User\n\nFix TestWall\n\n## Claude\n\n" +
		"- Read wall.go\n- Edited wall.go (+12 -3)\n- Ran `go test ./x`, failed\n\nIt waits on the hub now.\n"
	if got := transcriptMarkdown(s, false); got != want {
		t.Fatalf("got\n%s\nwant\n%s", got, want)
	}
}
