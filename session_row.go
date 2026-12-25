package main

import (
	"slices"
	"strings"
	"switchboard/driver"
	"sync"
	"time"

	caution "github.com/nullentropy/caution"
)

type replyLine struct {
	text  string
	once  sync.Once
	spans []caution.Span
}

func (l *replyLine) shown() []caution.Span {
	l.once.Do(func() { l.spans = oneLineSpans(markdownSpans(l.text)) })
	return slices.Clone(l.spans)
}

func (s Status) replySpans() []caution.Span {
	if s.replied != nil && s.replied.text == s.Reply {
		return s.replied.shown()
	}
	return oneLineSpans(markdownSpans(s.Reply))
}

type toolStep struct {
	Tool, Text string
	Failed, BG bool
}

type latestOutput struct {
	Kind        EntryKind
	Text, Title string
}

const stepsKept = 4

func lastSteps(es []Entry) []toolStep {
	var steps []toolStep
	for i := len(es) - 1; i >= 0 && len(steps) < stepsKept; i-- {
		if e := es[i]; e.Kind == EntryTool {
			steps = append(steps, toolStep{e.Tool, e.Text, e.Failed, e.BG})
		}
	}
	slices.Reverse(steps)
	return steps
}

func latestOutputOf(es []Entry) latestOutput {
	for i := len(es) - 1; i >= 0; i-- {
		switch e := es[i]; e.Kind {
		case EntryAssistant:
			return latestOutput{Kind: e.Kind, Text: e.Text}
		case EntryWidget:
			return latestOutput{Kind: e.Kind, Text: e.Widget.Kind, Title: e.Widget.Title}
		case EntryUser:
			return latestOutput{}
		}
	}
	return latestOutput{}
}

func unseenSince(es []Entry, seen time.Time) bool {
	if seen.IsZero() {
		return false
	}
	for i := len(es) - 1; i >= 0; i-- {
		switch e := es[i]; {
		case e.At.IsZero():
		case !e.At.After(seen):
			return false
		case labelledOther(e):
			return true
		}
	}
	return false
}

type sessionRow struct {
	Status
	Waiting   string
	LastReply string
}

func (a *Agent) row() sessionRow {
	r := sessionRow{Status: a.Status()}
	r.LastReply = driver.OneLine(r.Reply)
	if len(r.Pending) > 0 {
		r.Waiting = strings.TrimSpace(r.Pending[0].Tool + " " + r.Pending[0].Summary)
	}
	return r
}

func (s Status) turnSeconds(now time.Time) int64 {
	if (s.State == Working || s.State == Starting || s.State == NeedsYou) && !s.TurnFrom.IsZero() {
		return int64(now.Sub(s.TurnFrom).Seconds())
	}
	return 0
}
