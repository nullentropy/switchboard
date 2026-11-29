package main

import (
	"encoding/json"
	"fmt"
	"log"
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
	{"fix-login-redirect", "web-app", "fix-login-redirect", "", "Ship SSO"},
	{"sso-callback", "web-app", "saml-callback", "codex", "Ship SSO"},
	{"billing-api", "billing-service", "stripe-webhooks", "", ""},
	{"invoice-pdf", "billing-service", "invoice-pdf-export", "gemini", ""},
	{"sso-docs", "docs-site", "sso-setup-guide", "gemini", "Ship SSO"},
	{"deploy-staging", "infra", "terraform-1.9", "codex", ""},
	{"flaky-ci", "infra", "retry-flaky-tests", "", ""},
}

var demoLines = map[string][]string{
	"Think": {"Thinking"},
	"Read":  {"Read internal/auth/redirect.go", "Grep \"SafeRedirect\"", "Glob **/*_test.go", "Read docs/sso.md"},
	"Code":  {"Edit internal/auth/redirect.go", "Write internal/billing/webhook.go", "Edit web/src/LoginForm.tsx"},
	"Test":  {"Bash go test ./internal/...", "Bash npm test -- login", "Bash golangci-lint run"},
	"Run":   {"Bash git status", "Bash make build", "Bash docker compose up -d db"},
}

var demoExtra = []string{"migrate-user-preferences-to-jsonb-and-backfill-old-rows", "rate-limit", "dark-mode", "search-index", "audit-log", "csv-export", "webhooks", "api-docs", "onboarding", "cache-warmup", "feature-flags", "i18n", "retry-queue"}

func (h *Hub) runDemo(n int) {
	home, _ := os.UserHomeDir()
	h.demo = true
	h.Dispatcher.drv = demoDriver{}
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
				if sha, err := git(dir, nil, "rev-parse", "HEAD"); err == nil {
					a.Meta.Checkpoints = []string{sha}
				}
			}
		}
		a.Entries = []Entry{
			{Kind: EntryUser, Text: "After login, next=//evil.example sends people off the site. Fix the redirect so only paths on our own host are allowed, with a test."},
			{Kind: EntryTool, Tool: "Grep", Text: "\"SafeRedirect\"", Detail: "internal/auth/redirect.go:5:func SafeRedirect(next string) string {\ninternal/auth/login.go:58:	http.Redirect(w, r, SafeRedirect(next), http.StatusFound)"},
			{Kind: EntryTool, Tool: "Read", Text: "internal/auth/redirect.go", Detail: "1	package auth\n2	\n3	import \"net/url\""},
			{Kind: EntryAssistant, Text: "`SafeRedirect` only rejects absolute URLs, and `//evil.example` parses with no scheme, so it passes as a path. I'll reject any URL with a host as well and add a test for both cases."},
		}
		a.Entries = append(a.Entries, demoEdits(p.provider, a.Meta.Cwd)...)
		a.Entries = append(a.Entries,
			Entry{Kind: EntryTool, Tool: "Bash", Text: "go test ./internal/auth/...", Detail: "ok  	example.com/web-app/internal/auth	0.31s", Rev: 1},
			Entry{Kind: EntryAssistant, Text: "Fixed. Only same-host paths are allowed now, and `TestSafeRedirect` covers `//evil.example` and `https://evil.example`."},
		)
		if p.goal != "" {
			a.Meta.Goal = p.goal
		}
		if p.title == "deploy-staging" {
			a.State = Failed
			a.Err = "Codex is not logged in. Run `codex login` in a terminal, then send again."
			h.agents = append(h.agents, a)
			continue
		}
		if i == 1 {
			a.State = NeedsYou
			a.Activity = "Wants to run Bash"
			a.TurnFrom = time.Now().Add(-95 * time.Second)
			a.Pending = []*Pending{{ReqID: newID(), Tool: "Bash", Summary: "npm install passport-saml", Input: map[string]any{"command": "npm install passport-saml"}, CanAlways: true}}
		}
		h.agents = append(h.agents, a)
		if len(a.Meta.Checkpoints) > 0 {
			if _, err := a.Annotate(map[string]any{"path": demoRedirectPath, "start": 7,
				"note": "A protocol-relative URL like //evil.example has no scheme, so IsAbs let it through. Rejecting any host as well keeps plain paths like /settings working."}); err != nil {
				log.Printf("demo note: %v", err)
			}
		}
		go a.demoLoop(rand.New(rand.NewSource(int64(rng.Int() + i))))
	}
	if n == 0 {
		return
	}
	notes := newAgent(h, Meta{ID: newID(), Title: "release-notes", Goal: "Release 2.4",
		Cwd: filepath.Join(home, "code", "web-app"), Mode: "default", Created: now.Add(-40 * time.Minute)})
	notes.State = Ready
	notes.Branch = "release-2.4"
	notes.Cost = 0.84
	notes.Entries = []Entry{
		{Kind: EntryUser, Text: "Write the release notes for 2.4 from the PRs merged since 2.3."},
		{Kind: EntryAssistant, Text: "The 2.4 notes are in CHANGELOG.md, grouped by area, with a link to each PR."},
	}
	h.agents = append(h.agents, notes)
	h.doneGoals["Release 2.4"] = now.Add(-12 * time.Minute)
	h.Dispatcher.State = Ready
	h.Dispatcher.Entries = []Entry{
		{Kind: EntryUser, Text: "Ship SSO. Fix the login redirect in web-app, add the SAML callback, and write the setup guide."},
		{Kind: EntryTool, Tool: "mcp__switchboard__system_load", Detail: "load 2.1 of 10 cores"},
		{Kind: EntryTool, Tool: "mcp__switchboard__start_session", Text: "fix-login-redirect", Detail: "started"},
		{Kind: EntryTool, Tool: "mcp__switchboard__start_session", Text: "sso-callback", Detail: "started"},
		{Kind: EntryTool, Tool: "mcp__switchboard__start_session", Text: "sso-docs", Detail: "started"},
		{Kind: EntryAssistant, Text: "Started fix-login-redirect, sso-callback and sso-docs on Ship SSO. sso-callback is waiting for you to allow `npm install passport-saml`."},
	}
	h.settings.Interfaces = map[string]json.RawMessage{"Focus": json.RawMessage(demoInterface)}
}

const demoInterface = `{"name": "Focus", "slots": {
  "header": {"type": "hstack", "props": {"gap": 18, "pad": 12, "align": "center"}, "kids": [
    {"type": "label", "text": "FOCUS", "props": {"mono": true, "weight": 700, "fontSize": 15, "color": "$accent"}},
    {"type": "label", "text": "{{totals.need}} need you", "props": {"color": "$stNeed", "fontSize": 14}},
    {"type": "label", "text": "{{totals.work}} in flight", "props": {"color": "$stWork", "fontSize": 14}},
    {"type": "label", "text": "{{totals.done}} done", "props": {"color": "$inkDim", "fontSize": 14}},
    {"type": "label", "if": "totals.spentKnown && !totals.spentPartial", "text": "${{totals.spent}} spent", "props": {"mono": true, "color": "$inkFaint", "fontSize": 13}},
    {"type": "label", "if": "totals.spentPartial", "text": "${{totals.spent}}+ spent", "props": {"mono": true, "color": "$inkFaint", "fontSize": 13}},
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
		a.Entries = append(a.Entries, Entry{Kind: EntryUser, Text: "Carry on with the next step."})
		a.mu.Unlock()
		a.changed()
		a.demoTurn(rng)
		sleep(3000, 9000)
	}
}

func (a *Agent) demoTurn(rng *rand.Rand) {
	sleep := func(lo, hi int) { time.Sleep(time.Duration(lo+rng.Intn(hi-lo)) * time.Millisecond) }
	path := []string{"Think", "Read", "Read", "Code", "Test", "Code", "Test", "Run", "Think"}
	for _, st := range path {
		a.mu.Lock()
		a.station = st
		lines := demoLines[st]
		a.Activity = lines[rng.Intn(len(lines))]
		if tool, rest, ok := strings.Cut(a.Activity, " "); ok {
			a.Entries = append(a.Entries, Entry{Kind: EntryTool, Tool: tool, Text: rest, Detail: "ok", Failed: st == "Test" && rng.Intn(5) == 0, Rev: 1})
			if e := &a.Entries[len(a.Entries)-1]; e.Failed {
				e.Detail = "--- FAIL: TestWebhookSignature (0.02s)\n    webhook_test.go:41: signature mismatch\nFAIL"
			} else if tool == "Edit" {
				e.Detail = "ok"
				e.Diff = claudeEditDiff("Edit", demoRedirectEdit(filepath.Join(a.Meta.Cwd, rest)))
			}
		}
		if st == "Read" && rng.Intn(3) == 0 && len(a.subs) == 0 {
			id := newID()
			a.subs = map[string]*Sub{id: {ID: id, Desc: "Find the callers", Kind: "agent", Activity: "Grep \"SafeRedirect\"", Start: time.Now()}}
			a.subOrder = []string{id}
		}
		a.Cost += 0.01 + rng.Float64()*0.03
		if st == "Code" && rng.Intn(4) == 0 {
			a.Pending = []*Pending{{ReqID: newID(), Tool: "Edit", Summary: demoRedirectPath}}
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
	a.Entries = append(a.Entries, Entry{Kind: EntryAssistant, Text: "Done. The change is in and the tests pass."})
	a.mu.Unlock()
	a.changed()
}

func demoRedirectEdit(path string) map[string]any {
	return map[string]any{"file_path": path,
		"old_string": "\tu, err := url.Parse(next)\n\tif err != nil || u.IsAbs() {",
		"new_string": "\tu, err := url.Parse(next)\n\tif err != nil || u.Scheme != \"\" || u.Host != \"\" {"}
}

func demoEdits(provider, cwd string) []Entry {
	redirect := filepath.Join(cwd, demoRedirectPath)
	switch provider {
	case "codex":
		changes := []any{map[string]any{"path": redirect, "kind": map[string]any{"type": "update"},
			"diff": "@@ -5,6 +5,6 @@\n func SafeRedirect(next string) string {\n \tu, err := url.Parse(next)\n-\tif err != nil || u.IsAbs() {\n+\tif err != nil || u.Scheme != \"\" || u.Host != \"\" {\n \t\treturn \"/\"\n \t}\n \treturn next\n"},
			map[string]any{"path": filepath.Join(cwd, demoSSOPath), "kind": map[string]any{"type": "add"}, "diff": demoSSO}}
		return []Entry{{Kind: EntryTool, Tool: "Edit", Text: demoRedirectPath + ", " + demoSSOPath, Rev: 1, Diff: codexChangeDiffs(changes)}}
	case "gemini":
		call := map[string]any{"content": []any{map[string]any{"type": "diff", "path": redirect, "oldText": demoRedirectBefore, "newText": demoRedirectAfter}}}
		return []Entry{{Kind: EntryTool, Tool: "Edit", Text: demoRedirectPath, Rev: 1, Diff: geminiDiffs(call)}}
	}
	var edits []any
	for _, n := range []int{4, 120, 7999} {
		var old, nw strings.Builder
		for i := n - 2; i <= n+2; i++ {
			fmt.Fprintf(&old, demoCaseOld, i, i)
			fmt.Fprintf(&nw, demoCaseNew, i, i)
		}
		edits = append(edits, map[string]any{"old_string": old.String(), "new_string": nw.String()})
	}
	tool := func(name, path string, in map[string]any) Entry {
		in["file_path"] = path
		return Entry{Kind: EntryTool, Tool: name, Text: shortPath(path), Rev: 1, Detail: "ok", Diff: claudeEditDiff(name, in)}
	}
	return []Entry{
		tool("Edit", redirect, demoRedirectEdit(redirect)),
		tool("MultiEdit", filepath.Join(cwd, demoCasesPath), map[string]any{"edits": edits}),
		tool("Write", filepath.Join(cwd, demoRedirectTestPath), map[string]any{"content": demoRedirectTest}),
	}
}

type demoDriver struct{}

func (demoDriver) launch(*Agent) (*proc, error) { return nil, nil }

func (demoDriver) send(a *Agent, text string, _ []Image) error {
	switch {
	case a == a.hub.Dispatcher:
		go a.demoSwarm()
	case a.Snapshot().Meta.About != nil:
		go a.demoTalk()
	default:
		go a.demoTurn(rand.New(rand.NewSource(int64(len(text) + len(a.Snapshot().Meta.Title)))))
	}
	return nil
}

func (demoDriver) interrupt(*Agent)                                               {}
func (demoDriver) answer(*Agent, *Pending, bool, bool, map[string]string, string) {}
func (demoDriver) setMode(*Agent, string)                                         {}
func (demoDriver) setEffort(*Agent, string)                                       {}
func (demoDriver) history(*Agent)                                                 {}

func (a *Agent) demoSay(pause time.Duration, activity string, e Entry) {
	time.Sleep(pause)
	a.mu.Lock()
	a.Activity = activity
	a.addEntry(e)
	a.mu.Unlock()
	a.changed()
}

func (a *Agent) demoDone(text string) {
	a.mu.Lock()
	a.addEntry(Entry{Kind: EntryAssistant, Text: text})
	a.State = Ready
	a.Activity = ""
	a.station = ""
	a.mu.Unlock()
	a.changed()
}

var demoSwarmTasks = []struct{ title, provider, prompt string }{
	{"ci-module-cache", "", "In ~/code/infra, cache the Go module and build caches in .github/workflows/ci.yml, keyed on go.sum. Done when a second run restores the cache. Do not touch the test or lint jobs."},
	{"ci-test-shards", "codex", "In ~/code/infra, split the test job in ci.yml into four shards by package. Done when all four pass and the job is under five minutes. Do not touch caching or lint."},
	{"ci-lint-dedupe", "gemini", "In ~/code/infra, remove the lint step that runs twice in ci.yml and keep the one in the lint job. Done when lint runs once per push. Do not touch the test job."},
}

func (a *Agent) demoSwarm() {
	h := a.hub
	home, _ := os.UserHomeDir()
	a.demoSay(1200*time.Millisecond, "Checking the load", Entry{Kind: EntryTool, Tool: "mcp__switchboard__system_load", Detail: "load 2.4 of 10 cores"})
	var names []string
	for _, t := range demoSwarmTasks {
		time.Sleep(700 * time.Millisecond)
		s, err := h.New(Meta{Provider: t.provider, Title: t.title, Cwd: filepath.Join(home, "code", "infra"),
			Mode: "default", Parent: "dispatcher", Goal: "Speed up CI"}, false)
		if err != nil {
			log.Printf("demo swarm: %v", err)
			continue
		}
		s.Send(t.prompt)
		names = append(names, t.title)
		a.demoSay(0, "Starting sessions", Entry{Kind: EntryTool, Tool: "mcp__switchboard__start_session", Text: t.title, Detail: "started"})
	}
	time.Sleep(900 * time.Millisecond)
	a.demoDone("Started " + strings.Join(names, ", ") + " on Speed up CI. Each one changes a different job, so none will wait on another. I'll tell you when they finish.")
}

func (a *Agent) demoTalk() {
	a.demoSay(1500*time.Millisecond, "Read "+demoRedirectPath, Entry{Kind: EntryTool, Tool: "Read", Text: demoRedirectPath, Detail: "ok"})
	a.demoSay(1200*time.Millisecond, "Grep \"SafeRedirect\"", Entry{Kind: EntryTool, Tool: "Grep", Text: "\"SafeRedirect\"", Detail: "internal/auth/login.go:58:\thttp.Redirect(w, r, SafeRedirect(next), http.StatusFound)"})
	time.Sleep(1500 * time.Millisecond)
	a.demoDone("The fix is right, and the note's reason holds: `//evil.example` is rejected now. One gap: some browsers treat `/\\evil.example` as `//evil.example`, and it parses as a plain path. Reject a `next` that starts with `/\\` too, and add both cases to `TestSafeRedirect`.")
}
