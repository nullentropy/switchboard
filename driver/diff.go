package driver

import (
	"fmt"
	"strings"

	"switchboard/repo"
)

func ClaudeEditDiff(name string, in map[string]any) []repo.FileDiff {
	str := func(m map[string]any, k string) string { s, _ := m[k].(string); return s }
	path := str(in, "file_path")
	var lines []repo.DiffLine
	switch name {
	case "Edit":
		lines = repo.LineDiff(str(in, "old_string"), str(in, "new_string"), false)
	case "MultiEdit":
		edits, _ := in["edits"].([]any)
		for i, e := range edits {
			em, _ := e.(map[string]any)
			if len(edits) > 1 {
				lines = append(lines, repo.DiffLine{Kind: '@', Text: fmt.Sprintf("Edit %d of %d", i+1, len(edits))})
			}
			lines = append(lines, repo.LineDiff(str(em, "old_string"), str(em, "new_string"), false)...)
		}
	case "Write":
		lines = repo.AllLines('+', str(in, "content"), true)
	default:
		return nil
	}
	if path == "" {
		return nil
	}
	return []repo.FileDiff{repo.EditFile(path, lines)}
}

func ClaudePatchDiff(res map[string]any) []repo.FileDiff {
	path, _ := res["filePath"].(string)
	hunks, _ := res["structuredPatch"].([]any)
	if path == "" || len(hunks) == 0 {
		return nil
	}
	num := func(m map[string]any, k string) int { f, _ := m[k].(float64); return int(f) }
	var lines []repo.DiffLine
	for _, h := range hunks {
		hm, _ := h.(map[string]any)
		o, n := num(hm, "oldStart"), num(hm, "newStart")
		lines = append(lines, repo.DiffLine{Kind: '@', Text: fmt.Sprintf("@@ -%d,%d +%d,%d @@", o, num(hm, "oldLines"), n, num(hm, "newLines"))})
		body, _ := hm["lines"].([]any)
		for _, b := range body {
			s, _ := b.(string)
			if s == "" {
				continue
			}
			text := repo.ClipBytes(s[1:], repo.ChangeLimits.LineBytes)
			switch s[0] {
			case '+':
				lines = append(lines, repo.DiffLine{Kind: '+', New: n, Text: text})
				n++
			case '-':
				lines = append(lines, repo.DiffLine{Kind: '-', Old: o, Text: text})
				o++
			case ' ':
				lines = append(lines, repo.DiffLine{Kind: ' ', Old: o, New: n, Text: text})
				o++
				n++
			case '\\':
				lines = append(lines, repo.DiffLine{Kind: '\\', Text: text})
			}
		}
	}
	return []repo.FileDiff{repo.EditFile(path, lines)}
}

func CodexChangeDiffs(changes []any) []repo.FileDiff {
	var out []repo.FileDiff
	for _, c := range changes {
		ch, _ := c.(map[string]any)
		path, _ := ch["path"].(string)
		diff, _ := ch["diff"].(string)
		kind, _ := ch["kind"].(string)
		if km, ok := ch["kind"].(map[string]any); ok {
			kind, _ = km["type"].(string)
		}
		if path == "" || diff == "" {
			continue
		}
		var lines []repo.DiffLine
		switch kind {
		case "add":
			lines = repo.AllLines('+', diff, true)
		case "delete":
			lines = repo.AllLines('-', diff, true)
		default:
			files := repo.ParsePatch(strings.NewReader("diff --git a/f b/f\n"+diff), repo.ChangeLimits)
			if len(files) == 0 || len(files[0].Lines) == 0 {
				continue
			}
			f := repo.EditFile(path, files[0].Lines)
			f.Added, f.Deleted, f.More = files[0].Added, files[0].Deleted, f.More+files[0].More
			out = append(out, f)
			continue
		}
		out = append(out, repo.EditFile(path, lines))
	}
	return out
}

func GeminiDiffs(call map[string]any) []repo.FileDiff {
	var out []repo.FileDiff
	items, _ := call["content"].([]any)
	for _, c := range items {
		cm, _ := c.(map[string]any)
		if cm["type"] != "diff" {
			continue
		}
		path, _ := cm["path"].(string)
		oldText, _ := cm["oldText"].(string)
		newText, _ := cm["newText"].(string)
		if path == "" {
			continue
		}
		out = append(out, repo.EditFile(path, repo.LineDiff(oldText, newText, true)))
	}
	return out
}
