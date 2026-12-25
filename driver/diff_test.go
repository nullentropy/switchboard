package driver

import (
	"fmt"
	"strings"
	"switchboard/repo"
	"testing"
)

func kinds(lines []repo.DiffLine) string {
	var b strings.Builder
	for _, l := range lines {
		b.WriteByte(l.Kind)
	}
	return b.String()
}

func TestEditDiffFromOldAndNewString(t *testing.T) {
	d := ClaudeEditDiff("Edit", map[string]any{
		"file_path":  "/towel/guide.txt",
		"old_string": "Don't Panic\nThe answer is 41\nMostly harmless",
		"new_string": "Don't Panic\nThe answer is 42\nMostly harmless",
	})
	if len(d) != 1 || d[0].Path != "/towel/guide.txt" || d[0].Added != 1 || d[0].Deleted != 1 {
		t.Fatalf("got %+v", d)
	}
	if got := kinds(d[0].Lines); got != " -+ " {
		t.Fatalf("kinds %q", got)
	}
	if l := d[0].Lines[2]; l.Text != "The answer is 42" || l.Old != 0 || l.New != 0 {
		t.Fatalf("added line %+v; Edit snippets have no file positions", l)
	}
}

func TestEditDiffDropsFarContext(t *testing.T) {
	var old strings.Builder
	for i := 1; i <= 20; i++ {
		fmt.Fprintf(&old, "mouse %d\n", i)
	}
	nw := strings.Replace(old.String(), "mouse 10\n", "dolphin 10\n", 1)
	d := ClaudeEditDiff("Edit", map[string]any{"file_path": "/earth", "old_string": old.String(), "new_string": nw})
	if got := kinds(d[0].Lines); got != "@   -+   @" {
		t.Fatalf("kinds %q", got)
	}
}

func TestMultiEditDiffKeepsEachEdit(t *testing.T) {
	d := ClaudeEditDiff("MultiEdit", map[string]any{
		"file_path": "/heart-of-gold/drive.go",
		"edits": []any{
			map[string]any{"old_string": "probability: 1", "new_string": "probability: infinite"},
			map[string]any{"old_string": "tea: false\ncrew: 2", "new_string": "tea: true\ncrew: 2\nrobot: marvin"},
		},
	})
	if len(d) != 1 || d[0].Added != 3 || d[0].Deleted != 2 {
		t.Fatalf("got %+v", d)
	}
	if got := kinds(d[0].Lines); got != "@-+@-+ +" {
		t.Fatalf("kinds %q", got)
	}
	if d[0].Lines[3].Text != "Edit 2 of 2" {
		t.Fatalf("second header %+v", d[0].Lines[3])
	}
}

func TestWriteDiffIsAllAdded(t *testing.T) {
	d := ClaudeEditDiff("Write", map[string]any{"file_path": "/magrathea/fjords.go", "content": "package magrathea\n\nconst Coast = \"Norway\"\n"})
	if len(d) != 1 || d[0].Added != 3 || d[0].Deleted != 0 {
		t.Fatalf("got %+v", d)
	}
	if got := kinds(d[0].Lines); got != "+++" {
		t.Fatalf("kinds %q", got)
	}
	if d[0].Lines[2].New != 3 || d[0].Lines[2].Text != `const Coast = "Norway"` {
		t.Fatalf("last line %+v", d[0].Lines[2])
	}
}

func TestWriteResultPatchPositions(t *testing.T) {
	d := ClaudePatchDiff(map[string]any{
		"filePath": "/magrathea/fjords.go",
		"structuredPatch": []any{map[string]any{
			"oldStart": float64(41), "oldLines": float64(2), "newStart": float64(41), "newLines": float64(2),
			"lines": []any{" // Slartibartfast", "-const Fjords = 41", "+const Fjords = 42"},
		}},
	})
	if len(d) != 1 || d[0].Added != 1 || d[0].Deleted != 1 || kinds(d[0].Lines) != "@ -+" {
		t.Fatalf("got %+v", d)
	}
	if l := d[0].Lines[3]; l.New != 42 {
		t.Fatalf("added line %+v", l)
	}
	if ClaudePatchDiff(map[string]any{"filePath": "/x", "structuredPatch": []any{}}) != nil {
		t.Fatal("an empty patch should leave the diff built from the input")
	}
}

func TestCodexUnifiedDiff(t *testing.T) {
	d := CodexChangeDiffs([]any{
		map[string]any{"path": "/vogon/poetry.md", "kind": map[string]any{"type": "update"},
			"diff": "@@ -3,2 +3,2 @@\n Oh freddled gruntbuggly,\n-Thy micturations\n+Thy micturations are to me\n"},
		map[string]any{"path": "/vogon/new.md", "kind": map[string]any{"type": "add"}, "diff": "a\nb\n"},
	})
	if len(d) != 2 || d[0].Added != 1 || d[0].Deleted != 1 || kinds(d[0].Lines) != "@ -+" || d[0].Lines[3].New != 4 {
		t.Fatalf("update %+v", d)
	}
	if d[1].Added != 2 || kinds(d[1].Lines) != "++" {
		t.Fatalf("add %+v", d[1])
	}
}

func TestGeminiDiffBlock(t *testing.T) {
	d := GeminiDiffs(map[string]any{"content": []any{map[string]any{"type": "diff", "path": "/towel.txt",
		"oldText": "bring a towel\n", "newText": "always bring a towel\n"}}})
	if len(d) != 1 || d[0].Added != 1 || d[0].Deleted != 1 || d[0].Lines[1].New != 1 {
		t.Fatalf("got %+v", d)
	}
}
