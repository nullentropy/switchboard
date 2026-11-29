package main

import (
	"encoding/json"
	"fmt"
	"math/rand"
	"os"
	"path/filepath"
	"strings"
	"time"
)

type demoPlan struct {
	title, folder, branch, provider, goal string
}

var demoPlans = []demoPlan{
	{"zaphod", "heart-of-gold", "fix-drive-timeout", "", "Find the Question"},
	{"trillian", "heart-of-gold", "nutrimatic-tea", "codex", "Find the Question"},
	{"fjords", "magrathea", "norway", "", ""},
	{"42", "magrathea", "drop-deep-thought", "gemini", ""},
	{"guide", "hitchhikers-guide", "main", "gemini", "Find the Question"},
	{"vogons", "vogon-fleet", "bypass-earth", "codex", ""},
	{"marvin", "vogon-fleet", "ci-retry", "", ""},
}

var demoLines = map[string][]string{
	"Think": {"Thinking"},
	"Read":  {"Read src/drive/improbability.go", "Grep \"towel\"", "Glob **/*_test.go", "Read docs/babel-fish.md"},
	"Code":  {"Edit src/drive/improbability.go", "Write internal/magrathea/fjords.go", "Edit web/guide/Entry.tsx"},
	"Test":  {"Bash go test ./drive/...", "Bash npm test -- guide", "Bash golangci-lint run"},
	"Run":   {"Bash git status", "Bash make build", "Bash docker compose up -d db"},
}

var demoExtra = []string{"tune-the-improbability-drive-and-brew-a-pot-of-tea", "towels", "babel-fish", "dolphins", "mice", "milliways", "bistromath", "agrajag", "petunias", "forty-two", "slartibartfast", "vogon-poetry", "pan-galactic"}

func (h *Hub) runDemo(n int) {
	home, _ := os.UserHomeDir()
	rng := rand.New(rand.NewSource(7))
	now := time.Now()
	h.limits = map[string]Limits{
		"claude": {Five: 37, Week: 12, HasFive: true, HasWeek: true, FiveResets: now.Add(97 * time.Minute), WeekResets: now.Add(105 * time.Hour)},
		"codex":  {Five: 74, Week: 93, HasFive: true, HasWeek: true, FiveResets: now.Add(3 * time.Hour)},
	}
	for i := range n {
		p := demoPlans[i%len(demoPlans)]
		if i >= len(demoPlans) {
			p.title = demoExtra[(i-len(demoPlans))%len(demoExtra)]
			p.goal = ""
			p.provider = []string{"", "codex", "gemini"}[i%3]
		}
		a := newAgent(h, Meta{ID: newID(), Provider: p.provider, Title: p.title,
			Cwd: filepath.Join(home, "code", p.folder), Mode: "default", Created: time.Now()})
		a.State = Ready
		a.Branch = p.branch
		if i == 0 {
			if dir := demoRepo(); dir != "" {
				a.Meta.Cwd, a.Meta.Repo = dir, dir
			}
		}
		a.Entries = []Entry{
			{Kind: EntryUser, Text: "The Improbability Drive cuts out after 42 seconds instead of 42 minutes. Find out why and fix it, with a test."},
			{Kind: EntryTool, Tool: "Grep", Text: "\"Duration\"", Detail: "src/drive/improbability.go:42:	Duration: 42,\nsrc/drive/improbability_test.go:18:	// Duration"},
			{Kind: EntryTool, Tool: "Read", Text: "src/drive/improbability.go", Detail: "1	package drive\n2	\n3	import \"time\""},
			{Kind: EntryAssistant, Text: "The drive's `Duration` is set in seconds but the config value is in minutes, so `42` becomes 42 seconds. I'll convert it where the config is read and add a test that checks a 42-minute jump."},
		}
		a.Entries = append(a.Entries, demoEdits(p.provider, a.Meta.Cwd)...)
		a.Entries = append(a.Entries,
			Entry{Kind: EntryTool, Tool: "Bash", Text: "go test ./drive/...", Detail: "ok  	example/drive	0.042s", Rev: 1},
			Entry{Kind: EntryAssistant, Text: "Fixed. Jumps now last the configured 42 minutes, and `TestJumpLastsTheConfiguredTime` covers it."},
		)
		if p.goal != "" {
			a.Meta.Goal = p.goal
		}
		if p.title == "vogons" {
			a.State = Failed
			a.Err = "Codex is not logged in. Run `codex login` in a terminal, then send again."
			h.agents = append(h.agents, a)
			continue
		}
		if i == 1 {
			a.State = NeedsYou
			a.Activity = "Wants to run Bash"
			a.TurnFrom = time.Now().Add(-95 * time.Second)
			a.Pending = []*Pending{{ReqID: newID(), Tool: "Bash", Summary: "npm install babel-fish@42", Input: map[string]any{"command": "npm install babel-fish@42"}, CanAlways: true}}
		}
		h.agents = append(h.agents, a)
		go a.demoLoop(rand.New(rand.NewSource(int64(rng.Int() + i))))
	}
	if n == 0 {
		return
	}
	earth := newAgent(h, Meta{ID: newID(), Title: "earth-mk2", Goal: "Build Earth",
		Cwd: filepath.Join(home, "code", "magrathea"), Mode: "default", Created: now.Add(-40 * time.Minute)})
	earth.State = Ready
	earth.Branch = "earth-mk2"
	earth.Cost = 0.84
	earth.Entries = []Entry{
		{Kind: EntryUser, Text: "Build a replacement Earth from the backup. Fjords included."},
		{Kind: EntryAssistant, Text: "Earth Mk II is built from the backup, fjords and all. The mice have signed it off."},
	}
	h.agents = append(h.agents, earth)
	h.doneGoals["Build Earth"] = now.Add(-12 * time.Minute)
	h.Dispatcher.State = Ready
	h.Dispatcher.Entries = []Entry{
		{Kind: EntryUser, Text: "Find the Question. Check the drive timeout in heart-of-gold, then search the Guide for anything about towels."},
		{Kind: EntryTool, Tool: "mcp__switchboard__system_load", Detail: "load 2.1 of 10 cores"},
		{Kind: EntryTool, Tool: "mcp__switchboard__start_session", Text: "zaphod", Detail: "started"},
		{Kind: EntryTool, Tool: "mcp__switchboard__start_session", Text: "trillian", Detail: "started"},
		{Kind: EntryTool, Tool: "mcp__switchboard__start_session", Text: "guide", Detail: "started"},
		{Kind: EntryAssistant, Text: "Started zaphod, trillian and guide on Find the Question. trillian is waiting for you to allow `npm install babel-fish@42`."},
	}
	h.settings.Interfaces = map[string]json.RawMessage{"Heart of Gold": json.RawMessage(demoInterface)}
}

const demoInterface = `{"name": "Heart of Gold", "slots": {
  "header": {"type": "hstack", "props": {"gap": 18, "pad": 12, "align": "center"}, "kids": [
    {"type": "label", "text": "HEART OF GOLD", "props": {"mono": true, "weight": 700, "fontSize": 15, "color": "$accent"}},
    {"type": "label", "text": "{{totals.need}} need you", "props": {"color": "$stNeed", "fontSize": 14}},
    {"type": "label", "text": "{{totals.work}} in flight", "props": {"color": "$stWork", "fontSize": 14}},
    {"type": "label", "text": "{{totals.done}} done", "props": {"color": "$inkDim", "fontSize": 14}},
    {"type": "label", "text": "${{totals.spent}} spent", "props": {"mono": true, "color": "$inkFaint", "fontSize": 13}},
    {"type": "panel", "props": {"fill": 1}},
    {"type": "sb.limits"}
  ]},
  "board": {"type": "vstack", "props": {"gap": 10, "pad": 22, "align": "stretch"}, "kids": [
    {"type": "sb.inbox"},
    {"type": "label", "text": "GOALS", "props": {"fontSize": 11, "weight": 700, "color": "$inkDim"}},
    {"type": "panel", "each": "goals", "as": "g", "if": "!g.done", "props": {"height": 44, "bg": "$panel", "radius": 6},
      "onClick": {"action": "filter_goal", "goal": "{{g.name}}"}, "kids": [
      {"type": "hstack", "props": {"anchor": "fill", "gap": 14, "align": "center", "pad": 12}, "kids": [
        {"type": "label", "text": "{{g.name}}", "props": {"weight": 700, "color": "$accent", "fontSize": 13}},
        {"type": "hstack", "each": "g.sessions", "as": "s", "props": {"gap": 6, "align": "center"}, "kids": [
          {"type": "sb.stateDot", "props": {"session": "{{s.id}}", "width": 14, "height": 14}},
          {"type": "label", "text": "{{s.title}}", "props": {"mono": true, "color": "$inkDim", "fontSize": 13}}
        ]}
      ]}
    ]},
    {"type": "label", "text": "IN FLIGHT", "props": {"fontSize": 11, "weight": 700, "color": "$inkDim"}},
    {"type": "grid", "props": {"columns": 2, "gap": 8}, "kids": [
      {"type": "panel", "each": "groups.work", "as": "s", "props": {"height": 92, "bg": "$panel", "radius": 6},
        "onClick": {"action": "open_session", "session": "{{s.id}}"}, "kids": [
        {"type": "vstack", "props": {"anchor": "fill", "gap": 8, "align": "stretch", "pad": 12}, "kids": [
          {"type": "hstack", "props": {"gap": 8, "align": "center"}, "kids": [
            {"type": "sb.stateDot", "props": {"session": "{{s.id}}", "width": 14, "height": 14}},
            {"type": "label", "text": "{{s.title}}", "props": {"mono": true, "weight": 700, "fontSize": 13}},
            {"type": "label", "text": "{{s.activity}}", "props": {"color": "$inkDim", "fontSize": 13}},
            {"type": "panel", "props": {"fill": 1}},
            {"type": "label", "text": "${{s.cost}}", "props": {"mono": true, "color": "$inkFaint", "fontSize": 12}}
          ]},
          {"type": "sb.activity", "props": {"session": "{{s.id}}", "height": 22}},
          {"type": "label", "text": "{{s.branch}}", "props": {"mono": true, "color": "$inkFaint", "fontSize": 11}}
        ]}
      ]}
    ]},
    {"type": "label", "text": "STRANDED", "props": {"fontSize": 11, "weight": 700, "color": "$inkDim"}},
    {"type": "panel", "each": "groups.fail", "as": "s", "props": {"height": 44, "border": "$stFail", "borderWidth": 1, "radius": 6},
      "onClick": {"action": "open_session", "session": "{{s.id}}"}, "kids": [
      {"type": "hstack", "props": {"anchor": "fill", "gap": 10, "align": "center", "pad": 12}, "kids": [
        {"type": "sb.stateDot", "props": {"session": "{{s.id}}", "width": 14, "height": 14}},
        {"type": "label", "text": "{{s.title}}", "props": {"mono": true, "weight": 700, "color": "$stFail", "fontSize": 13}},
        {"type": "label", "text": "{{s.branch}}", "props": {"mono": true, "color": "$inkDim", "fontSize": 13}}
      ]}
    ]}
  ]}
}}`

func (a *Agent) demoLoop(rng *rand.Rand) {
	sleep := func(lo, hi int) { time.Sleep(time.Duration(lo+rng.Intn(hi-lo)) * time.Millisecond) }
	sleep(200, 3000)
	for len(a.Snapshot().Pending) > 0 {
		time.Sleep(500 * time.Millisecond)
	}
	for {
		a.mu.Lock()
		a.State = Working
		a.TurnFrom = time.Now()
		a.Entries = append(a.Entries, Entry{Kind: EntryUser, Text: "Don't panic. Carry on with the next step."})
		a.mu.Unlock()
		a.changed()
		path := []string{"Think", "Read", "Read", "Code", "Test", "Code", "Test", "Run", "Think"}
		for _, st := range path {
			a.mu.Lock()
			a.station = st
			lines := demoLines[st]
			a.Activity = lines[rng.Intn(len(lines))]
			if tool, rest, ok := strings.Cut(a.Activity, " "); ok {
				a.Entries = append(a.Entries, Entry{Kind: EntryTool, Tool: tool, Text: rest, Detail: "ok", Failed: st == "Test" && rng.Intn(5) == 0, Rev: 1})
				if e := &a.Entries[len(a.Entries)-1]; e.Failed {
					e.Detail = "--- FAIL: TestDeepThoughtAnswer (0.02s)\n    answer_test.go:41: got 41, want 42\nFAIL"
				} else if tool == "Edit" {
					e.Detail = "ok"
					e.Diff = claudeEditDiff("Edit", demoDriveEdit(filepath.Join(a.Meta.Cwd, rest)))
				}
			}
			if st == "Read" && rng.Intn(3) == 0 && len(a.subs) == 0 {
				id := newID()
				a.subs = map[string]*Sub{id: {ID: id, Desc: "Consult the Guide", Kind: "agent", Activity: "Grep \"Improbability\"", Start: time.Now()}}
				a.subOrder = []string{id}
			}
			a.Cost += 0.01 + rng.Float64()*0.03
			if st == "Code" && rng.Intn(4) == 0 {
				a.Pending = []*Pending{{ReqID: newID(), Tool: "Edit", Summary: "src/drive/improbability.go"}}
				a.State = NeedsYou
				a.Activity = "Wants to run Edit"
				a.mu.Unlock()
				a.changed()
				sleep(6000, 12000)
				a.mu.Lock()
				a.Pending = nil
				a.State = Working
				a.Activity = "Thinking"
			}
			a.mu.Unlock()
			a.changed()
			sleep(1500, 4500)
		}
		a.mu.Lock()
		a.State = Ready
		a.station = ""
		a.Activity = ""
		a.subs = nil
		a.subOrder = nil
		a.Entries = append(a.Entries, Entry{Kind: EntryAssistant, Text: "Done. The change is in, the tests pass, and the answer is still 42."})
		a.mu.Unlock()
		a.changed()
		sleep(3000, 9000)
	}
}

func demoDriveEdit(path string) map[string]any {
	return map[string]any{"file_path": path,
		"old_string": "func Jump(cfg Config) time.Duration {\n\treturn time.Duration(cfg.JumpMinutes) * time.Second\n}",
		"new_string": "func Jump(cfg Config) time.Duration {\n\treturn time.Duration(cfg.JumpMinutes) * time.Minute\n}"}
}

func demoEdits(provider, cwd string) []Entry {
	drive := filepath.Join(cwd, "src/drive/improbability.go")
	switch provider {
	case "codex":
		changes := []any{map[string]any{"path": drive, "kind": map[string]any{"type": "update"},
			"diff": "@@ -8,4 +8,4 @@\n \n func Jump(cfg Config) time.Duration {\n-\treturn time.Duration(cfg.JumpMinutes) * time.Second\n+\treturn time.Duration(cfg.JumpMinutes) * time.Minute\n }\n"},
			map[string]any{"path": filepath.Join(cwd, "src/babel/fish.go"), "kind": map[string]any{"type": "add"},
				"diff": "package babel\n\n// Translate puts a Babel fish in your ear.\nfunc Translate(s string) string {\n\treturn s\n}\n"}}
		return []Entry{{Kind: EntryTool, Tool: "Edit", Text: "src/drive/improbability.go, src/babel/fish.go", Rev: 1, Diff: codexChangeDiffs(changes)}}
	case "gemini":
		before := "package drive\n\nimport \"time\"\n\ntype Config struct {\n\tJumpMinutes int\n}\n\nfunc Jump(cfg Config) time.Duration {\n\treturn time.Duration(cfg.JumpMinutes) * time.Second\n}\n"
		call := map[string]any{"content": []any{map[string]any{"type": "diff", "path": drive, "oldText": before,
			"newText": strings.Replace(before, "time.Second", "time.Minute", 1)}}}
		return []Entry{{Kind: EntryTool, Tool: "Edit", Text: "src/drive/improbability.go", Rev: 1, Diff: geminiDiffs(call)}}
	}
	var edits []any
	for _, n := range []int{4, 42, 7999} {
		var old, nw strings.Builder
		for i := n - 2; i <= n+2; i++ {
			fmt.Fprintf(&old, "entry %d: Mostly harmless.\n", i)
			fmt.Fprintf(&nw, "entry %d: Mostly harmless, though the Vogons disagree.\n", i)
		}
		edits = append(edits, map[string]any{"old_string": old.String(), "new_string": nw.String()})
	}
	test := "package drive\n\nimport (\n\t\"testing\"\n\t\"time\"\n)\n\nfunc TestJumpLastsTheConfiguredTime(t *testing.T) {\n\tif got := Jump(Config{JumpMinutes: 42}); got != 42*time.Minute {\n\t\tt.Fatalf(\"got %v, want 42m\", got)\n\t}\n}\n"
	tool := func(name, path string, in map[string]any) Entry {
		in["file_path"] = path
		return Entry{Kind: EntryTool, Tool: name, Text: shortPath(path), Rev: 1, Detail: "ok", Diff: claudeEditDiff(name, in)}
	}
	return []Entry{
		tool("Edit", drive, demoDriveEdit(drive)),
		tool("MultiEdit", filepath.Join(cwd, "guide/entries.txt"), map[string]any{"edits": edits}),
		tool("Write", filepath.Join(cwd, "src/drive/improbability_test.go"), map[string]any{"content": test}),
	}
}
