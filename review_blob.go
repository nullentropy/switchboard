package main

import (
	"fmt"
	"path"
	"strings"

	caution "github.com/nullentropy/caution"

	"switchboard/repo"
)

func isFileComment(c Comment) bool { return c.Start == 0 }

func (rv *reviewView) showBlob(k reviewKey, g reviewGroup, fd repo.FileDiff) {
	l := rv.blob.fetch(rv.v, g.c, fd, func() {
		if rv.v.review == rv && rv.sel == k {
			rv.pick(k)
		}
	})
	switch {
	case l.pending:
		rv.message("Reading the file…")
	case l.err != "":
		rv.message(l.err)
	default:
		w, h := rv.diffSize()
		sig := fmt.Sprintf("%g\x00%g\x00%s", w, h, rv.fileCommentsSig(g, fd))
		rv.blob.show(rv.diffArea, sig, func() caution.Node {
			return rv.v.blobNode(fd, l.sides, w, h, rv.fileComments(g, fd))
		})
	}
}

func (rv *reviewView) fileThreads(g reviewGroup, fd repo.FileDiff) []prThread {
	var out []prThread
	if p := rv.d.pr; p != nil && g.pr {
		for _, t := range p.threads {
			if t.path == fd.Path {
				out = append(out, t)
			}
		}
	}
	return out
}

func (rv *reviewView) fileCommentsSig(g reviewGroup, fd repo.FileDiff) string {
	var b strings.Builder
	for _, c := range g.a.meta().Comments {
		if c.Path == fd.Path && isFileComment(c) {
			fmt.Fprintf(&b, "%s|%s|%s\x00", c.ID, c.By, c.Text)
		}
	}
	for _, t := range rv.fileThreads(g, fd) {
		fmt.Fprintf(&b, "t%d|%s\x00", t.id, threadText(t))
	}
	return b.String()
}

func (rv *reviewView) fileComments(g reviewGroup, fd repo.FileDiff) []caution.Node {
	var out []caution.Node
	for _, c := range g.a.meta().Comments {
		if c.Path != fd.Path || !isFileComment(c) {
			continue
		}
		who, acts := "Your comment", []rowAction{{"Edit", func() { rv.editComment(g.a, c) }}, {"Delete", func() { g.a.DropComments(c.ID) }}}
		if c.By == "agent" {
			who = "Drafted by the agent"
			acts = append([]rowAction{{"Keep", func() { g.a.SetComment(c.ID, c.Text) }}}, acts...)
		}
		out = append(out, rv.commentBlock(who, c.Text, acts))
	}
	for _, t := range rv.fileThreads(g, fd) {
		out = append(out, rv.commentBlock(threadWho(t), threadText(t), nil))
	}
	out = append(out, caution.Button("Comment on this file").OnClick(rv.commentOnFile))
	return out
}

func (rv *reviewView) commentBlock(who, text string, acts []rowAction) *caution.StackNode {
	head := []caution.Span{{Text: icNote, Font: "Lucide", Color: "$accent"}, {Text: "  " + who, Bold: true, Color: "$inkDim"}}
	run := map[string]func(){}
	for _, a := range acts {
		head = append(head, caution.Span{Text: "   " + a.label, Color: "$accent", Action: a.label})
		run[a.label] = a.run
	}
	return caution.VStack().Gap(4).Align("stretch").Kids(
		linkText(head, func(action string) {
			if fn := run[action]; fn != nil {
				fn()
			}
		}).FontSize(12),
		linkText(markdownSpans(strings.TrimSpace(text)), rv.v.openLink).FontSize(13).Selectable())
}

func (rv *reviewView) commentOnFile() {
	g, fd, ok := rv.lookup(rv.sel)
	if !ok {
		return
	}
	c := Comment{Path: fd.Path, Side: "new"}
	rv.commentDialog("Comment on "+path.Base(fd.Path), nil, "", "Save", func(text string) {
		c.Text = text
		g.a.AddComment(c)
	})
}
