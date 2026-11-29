package main

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	caution "github.com/nullentropy/caution"
)

func spansText(n *caution.Node) string {
	spans, _ := n.Prop("spans").([]caution.Span)
	var b strings.Builder
	for _, s := range spans {
		b.WriteString(s.Text)
	}
	return b.String()
}

func hasMarker(n *caution.Node, count string) bool {
	spans, _ := n.Prop("spans").([]caution.Span)
	i := slices.IndexFunc(spans, func(s caution.Span) bool { return s.Text == icNote && s.Font == "Lucide" })
	return i >= 0 && i+1 < len(spans) && strings.TrimSpace(spans[i+1].Text) == count
}

func twoFileNotes(t *testing.T) (*Hub, *Agent, string) {
	t.Helper()
	h, zaphod, dir := driveSession(t, "Zaphod")
	os.WriteFile(filepath.Join(dir, "magrathea", "a.txt"), []byte("fjords\n"), 0o644)
	mustAnnotate(t, zaphod, noteArgs("path", drivePath, "start", 10.0, "note", minutesWhy))
	mustAnnotate(t, zaphod, noteArgs("path", drivePath, "side", "old", "start", 10.0, "note", "Seconds were 60 times too short."))
	mustAnnotate(t, zaphod, noteArgs("path", "magrathea/a.txt", "start", 1.0, "note", "Slartibartfast won an award for these."))
	return h, zaphod, dir
}

func TestNoteCountsShowOnTheChipAndFileRows(t *testing.T) {
	_, zaphod, _ := twoFileNotes(t)
	_, p := openChanges(t, zaphod)
	p.drawChip()
	if !hasMarker(p.chipStat, "3") {
		t.Fatalf("chip: %q", spansText(p.chipStat))
	}
	counts := map[string]string{"magrathea/a.txt": "1", drivePath: "2"}
	for path, want := range counts {
		row := p.rows[path]
		found := false
		var walk func(n *caution.Node)
		walk = func(n *caution.Node) {
			if hasMarker(n, want) {
				found = true
			}
			for _, k := range n.Children() {
				walk(k)
			}
		}
		walk(row)
		if !found {
			t.Errorf("file row %s has no marker with %s", path, want)
		}
	}
}

func TestACollapsedEditRowCountsItsNotes(t *testing.T) {
	_, zaphod, dir := twoFileNotes(t)
	v, _ := openChanges(t, zaphod)
	v.focus.list = caution.VStack()
	patch := claudePatchDiff(map[string]any{"filePath": filepath.Join(dir, drivePath), "structuredPatch": []any{map[string]any{
		"oldStart": 9.0, "oldLines": 3.0, "newStart": 9.0, "newLines": 3.0,
		"lines": []any{" func Jump(cfg Config) time.Duration {", "-\treturn time.Duration(cfg.JumpMinutes) * time.Second", "+\treturn time.Duration(cfg.JumpMinutes) * time.Minute", " }"}}}})
	sh := v.focus.addTool(Entry{Kind: EntryTool, Tool: "Edit", Rev: 1, Detail: "ok", Diff: patch}, 0)
	if sh.open || !hasMarker(sh.stat, "2") {
		t.Fatalf("collapsed edit row: open %v stat %q", sh.open, spansText(sh.stat))
	}
}

func TestAHunkWithANoteMarksItsHeader(t *testing.T) {
	_, zaphod, _ := twoFileNotes(t)
	_, p := openChanges(t, zaphod)
	p.pick(drivePath)
	head := slices.IndexFunc(p.dv.lines, func(l diffLine) bool { return l.kind == '@' })
	for _, r := range p.dv.rows {
		if r.text.Prop("text") == strings.TrimSpace(p.dv.lines[head].text) || strings.HasPrefix(p.dv.lines[head].text, r.text.Prop("text").(string)) && r.text.Prop("text") != "" {
			if !hasMarker(r.act, "2") {
				t.Fatalf("hunk header act: %q", spansText(r.act))
			}
			return
		}
	}
	t.Fatal("no row paints the hunk header")
}

func TestNextNoteWalksEveryNoteAcrossFilesInOrder(t *testing.T) {
	_, zaphod, _ := twoFileNotes(t)
	v, p := openChanges(t, zaphod)
	var got []string
	for range 4 {
		v.nextNote(1)
		got = append(got, p.sel+" "+p.dv.focus)
	}
	notes := zaphod.Snapshot().Meta.Notes
	id := func(text string) string {
		return notes[slices.IndexFunc(notes, func(n Note) bool { return strings.HasPrefix(n.Text, text) })].ID
	}
	want := []string{
		"magrathea/a.txt " + id("Slartibartfast"),
		drivePath + " " + id("Seconds"),
		drivePath + " " + id("The config"),
		"magrathea/a.txt " + id("Slartibartfast"),
	}
	if !slices.Equal(got, want) {
		t.Fatalf("n order:\n%s\nwant\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
	v.nextNote(-1)
	if p.sel+" "+p.dv.focus != want[2] {
		t.Fatalf("N went to %s %s", p.sel, p.dv.focus)
	}
	lit := false
	for _, r := range p.dv.rows {
		if r.note.Prop("text") != "" && r.box.Prop("bg") == "$control" {
			lit = true
		}
	}
	if !lit {
		t.Fatal("the focused note is not highlighted")
	}
}

func TestNextNoteScrollsTheNoteIntoView(t *testing.T) {
	_, zaphod, dir := driveSession(t, "Zaphod")
	var b strings.Builder
	b.WriteString(driveAfter)
	for i := range 200 {
		b.WriteString("var Towel" + strings.Repeat("x", i%7) + " = 42\n")
	}
	b.WriteString("var Answer = 42\n")
	writeDrive(t, dir, b.String())
	mustAnnotate(t, zaphod, noteArgs("path", drivePath, "start", 212.0, "note", "Deep Thought took seven and a half million years."))
	v, p := openChanges(t, zaphod)
	p.dv.measure = func() (float64, float64) { return 1200, 300 }
	p.pick(drivePath)
	v.nextNote(1)
	n := slices.IndexFunc(p.dv.refs, func(r rowRef) bool { return r.spot >= 0 })
	if top := float64(n) * diffRowH; top < p.dv.top || top+diffRowH > p.dv.top+p.dv.h {
		t.Fatalf("note row at %v, view %v..%v", top, p.dv.top, p.dv.top+p.dv.h)
	}
}

func TestShortcutsHelpListsNextNote(t *testing.T) {
	v := openView(&Agent{}, &Agent{})
	v.openShortcuts()
	var all []string
	var walk func(n *caution.Node)
	walk = func(n *caution.Node) {
		if s, ok := n.Prop("text").(string); ok {
			all = append(all, s)
		}
		for _, k := range n.Children() {
			walk(k)
		}
	}
	walk(v.dialog)
	if !slices.ContainsFunc(all, func(s string) bool { return strings.Contains(s, "next note") }) {
		t.Fatalf("shortcuts: %q", all)
	}
}

func TestDiffRowsOverlapSoNoSeamShows(t *testing.T) {
	d := newDiffView()
	d.measure = func() (float64, float64) { return 900, 600 }
	d.setLines([]diffLine{{kind: '+', new: 1, text: "42"}, {kind: '+', new: 2, text: "43"}, {kind: '-', old: 1, text: "41"}}, "")
	for i := 0; i+1 < len(d.rows); i++ {
		h, _ := d.rows[i].box.Prop("height").(float64)
		if h <= diffRowH {
			t.Fatalf("row %d is %vpx tall in an %vpx slot, so the edge between rows shows the background", i, h, diffRowH)
		}
	}
}
