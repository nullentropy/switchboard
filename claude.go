package main

import (
	"bufio"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"
)

type claudeDriver struct{}

func claudeArgs(m Meta, extra []string) []string {
	args := []string{"-p", "--input-format", "stream-json", "--output-format", "stream-json", "--verbose",
		"--permission-prompt-tool", "stdio"}
	if m.Mode != "" {
		args = append(args, "--permission-mode", m.Mode)
	}
	if m.Model != "" {
		args = append(args, "--model", m.Model)
	}
	if m.Effort != "" {
		args = append(args, "--effort", m.Effort)
	}
	args = append(args, extra...)
	if m.About != nil {
		args = append(args, "--strict-mcp-config", "--disallowedTools", talkBlocked)
	}
	if m.Launched {
		return append(args, "--resume", m.ID)
	}
	return append(args, "--session-id", m.ID)
}

func (claudeDriver) launch(a *Agent) (*proc, error) {
	if err := checkBin(a.hub, "claude"); err != nil {
		return nil, err
	}
	a.mu.Lock()
	m := a.Meta
	a.mu.Unlock()
	var extra []string
	if a.extraArgs != nil {
		extra = a.extraArgs()
	} else {
		extra = a.hub.sessionMCPArgs(a)
	}
	args := claudeArgs(m, extra)
	var p *proc
	p, err := startProc(a, a.hub.bin("claude"), args, func(line []byte) {
		var msg map[string]any
		if json.Unmarshal(line, &msg) != nil {
			return
		}
		a.event(func() bool { return claudeApply(a, p, msg) })
	})
	if i := slices.Index(args, "--mcp-config"); i >= 0 && i+1 < len(args) {
		cfg := args[i+1]
		if err != nil {
			_ = os.Remove(cfg)
		} else {
			go func() { <-p.done; _ = os.Remove(cfg) }()
		}
	}
	return p, err
}

func (claudeDriver) send(a *Agent, text string, imgs []Image) error {
	return a.proc().writeJSON(claudeUserMessage(text, imgs))
}

func claudeControl(a *Agent, req map[string]any) {
	if p := a.proc(); p != nil {
		_ = p.writeJSON(map[string]any{"type": "control_request", "request_id": newID(), "request": req})
	}
}

func (claudeDriver) interrupt(a *Agent) { claudeControl(a, map[string]any{"subtype": "interrupt"}) }

func (claudeDriver) setMode(a *Agent, mode string) {
	claudeControl(a, map[string]any{"subtype": "set_permission_mode", "mode": mode})
}

func (claudeDriver) setEffort(a *Agent, effort string) {
	claudeControl(a, map[string]any{"subtype": "apply_flag_settings", "settings": map[string]any{"effortLevel": effort}})
	claudeControl(a, map[string]any{"subtype": "get_settings"})
}

func (claudeDriver) answer(a *Agent, p *Pending, allow, always bool, answers map[string]string, reason string) {
	var resp map[string]any
	if allow {
		input := p.Input
		if answers != nil {
			input = map[string]any{}
			for k, v := range p.Input {
				input[k] = v
			}
			input["answers"] = answers
		}
		resp = map[string]any{"behavior": "allow", "updatedInput": input}
		if always && len(p.Suggestions) > 0 {
			var perms []any
			for _, s := range p.Suggestions {
				if m, ok := s.(map[string]any); ok {
					c := map[string]any{}
					for k, v := range m {
						c[k] = v
					}
					c["destination"] = "session"
					perms = append(perms, c)
				}
			}
			resp["updatedPermissions"] = perms
		}
	} else {
		if reason == "" {
			reason = "The user declined this."
		}
		resp = map[string]any{"behavior": "deny", "message": reason}
	}
	if pr := a.proc(); pr != nil {
		_ = pr.writeJSON(map[string]any{"type": "control_response", "response": map[string]any{
			"subtype": "success", "request_id": p.ReqID, "response": resp}})
	}
}

func (a *Agent) proc() *proc {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.p
}

func claudeStation(tool string, in map[string]any) string {
	switch tool {
	case "Read", "Grep", "Glob", "LS", "WebFetch", "WebSearch", "NotebookRead", "ToolSearch":
		return "Read"
	case "Edit", "Write", "MultiEdit", "NotebookEdit":
		return "Code"
	case "Bash", "BashOutput", "Monitor":
		c, _ := in["command"].(string)
		return commandStation(c)
	}
	return "Think"
}

func claudeApply(a *Agent, p *proc, m map[string]any) bool {
	typ, _ := m["type"].(string)
	if parent, _ := m["parent_tool_use_id"].(string); parent != "" {
		return claudeSub(a, parent, m)
	}
	sub, _ := m["subtype"].(string)
	switch typ {
	case "system":
		switch sub {
		case "init":
			if a == a.hub.Dispatcher {
				id, _ := m["session_id"].(string)
				a.adoptSession(id)
			}
			if !a.replaying {
				a.wake()
			}
			if p != nil {
				go p.writeJSON(map[string]any{"type": "control_request", "request_id": newID(), "request": map[string]any{"subtype": "get_settings"}})
			}
			a.live()
			return true
		case "task_started", "task_notification", "background_tasks_changed":
			return claudeTask(a, sub, m)
		case "compact_boundary":
			return claudeCompacted(a, m)
		case "thinking_tokens":
			if a.State == Working && a.Activity != "Thinking" {
				a.think()
				return true
			}
		}
		return false
	case "conversation_reset":
		if a != a.hub.Dispatcher {
			return false
		}
		a.clearConversation()
		return true
	case "rate_limit_event":
		claudeLimits(a.hub, m)
		return false
	case "assistant":
		msg, _ := m["message"].(map[string]any)
		claudeContext(a, msg)
		blocks, _ := msg["content"].([]any)
		for _, b := range blocks {
			blk, _ := b.(map[string]any)
			switch blk["type"] {
			case "text":
				t, _ := blk["text"].(string)
				a.say(t)
			case "tool_use":
				name, _ := blk["name"].(string)
				id, _ := blk["id"].(string)
				input, _ := blk["input"].(map[string]any)
				if name == widgetToolFull {
					a.widgetUse(id, input)
					continue
				}
				sum := claudeSummary(name, input)
				a.toolStart(id, name, sum, claudeStation(name, input))
				if name == "AskUserQuestion" {
					a.Entries[a.toolIdx[id]].Questions = claudeQuestions(input)
				}
				a.setDiff(id, claudeEditDiff(name, input))
				if bg, _ := input["run_in_background"].(bool); bg {
					a.Entries[a.toolIdx[id]].BG = true
				}
				if (name == "Task" || name == "Agent") && !a.replaying {
					if a.subs == nil {
						a.subs = map[string]*Sub{}
					}
					a.subs[id] = &Sub{ID: id, Kind: "agent", Desc: sum, Start: time.Now()}
					a.subOrder = append(a.subOrder, id)
				}
			case "thinking":
				a.think()
			}
		}
		a.live()
		return true
	case "user":
		msg, _ := m["message"].(map[string]any)
		blocks, _ := msg["content"].([]any)
		changed := false
		for _, b := range blocks {
			blk, _ := b.(map[string]any)
			if blk["type"] != "tool_result" {
				continue
			}
			id, _ := blk["tool_use_id"].(string)
			text := resultText(blk["content"])
			if s, ok := a.subs[id]; ok {
				tur, _ := m["tool_use_result"].(map[string]any)
				if async, _ := tur["isAsync"].(bool); async {
					s.BG = true
				}
				if !s.BG {
					a.dropSub(id)
				}
			}
			isErr, _ := blk["is_error"].(bool)
			if !isErr {
				a.setDiff(id, claudePatchDiff(toolResult(m)))
			}
			if a.widgetResult(id, text, isErr) {
				changed = true
				continue
			}
			if a.toolEnd(id, text, isErr) {
				changed = true
			}
		}
		return changed
	case "result":
		claudeWindow(a, m)
		if c, ok := m["total_cost_usd"].(float64); ok {
			a.procCost = c
			a.Cost = a.costBase + c
		}
		errText := ""
		if isErr, _ := m["is_error"].(bool); isErr {
			errText, _ = m["result"].(string)
			if errText == "" {
				errText = sub
			}
		}
		if at, ok := limitResumeAt(errText, clock()); ok {
			a.waitLimit(errText, at)
			return true
		}
		a.turnEnd(errText)
		return true
	case "control_response":
		resp, _ := m["response"].(map[string]any)
		settings, _ := resp["response"].(map[string]any)
		applied, _ := settings["applied"].(map[string]any)
		effort, _ := applied["effort"].(string)
		if effort == "" || effort == a.effortSeen {
			return false
		}
		a.effortSeen = effort
		return true
	case "control_request":
		id, _ := m["request_id"].(string)
		req, _ := m["request"].(map[string]any)
		if req["subtype"] != "can_use_tool" {
			go p.writeJSON(map[string]any{"type": "control_response", "response": map[string]any{
				"subtype": "error", "request_id": id, "error": fmt.Sprintf("switchboard does not handle %v", req["subtype"])}})
			return false
		}
		name, _ := req["tool_name"].(string)
		input, _ := req["input"].(map[string]any)
		pd := &Pending{ReqID: id, Tool: name, Input: input, Summary: claudeSummary(name, input)}
		pd.Suggestions, _ = req["permission_suggestions"].([]any)
		pd.CanAlways = len(pd.Suggestions) > 0
		if name == "AskUserQuestion" {
			pd.Questions = claudeQuestions(input)
		}
		a.ask(pd)
		return true
	}
	return false
}

func claudeSub(a *Agent, parent string, m map[string]any) bool {
	s := a.subs[parent]
	if s == nil {
		return false
	}
	if m["type"] == "user" && !a.replaying {
		a.hub.changesSoon(a)
	}
	if m["type"] != "assistant" {
		return false
	}
	msg, _ := m["message"].(map[string]any)
	blocks, _ := msg["content"].([]any)
	for _, b := range blocks {
		blk, _ := b.(map[string]any)
		if blk["type"] == "tool_use" {
			name, _ := blk["name"].(string)
			input, _ := blk["input"].(map[string]any)
			s.Activity = strings.TrimSpace(name + " " + claudeSummary(name, input))
		}
	}
	return true
}

func claudeTask(a *Agent, sub string, m map[string]any) bool {
	if a.replaying {
		return false
	}
	if owned, _ := m["owned_by_subagent"].(bool); owned {
		return false
	}
	str := func(k string) string { s, _ := m[k].(string); return s }
	switch sub {
	case "task_started":
		id, typ := str("tool_use_id"), str("task_type")
		bg, _ := m["is_backgrounded"].(bool)
		s := a.subs[id]
		switch {
		case id == "":
			return false
		case s != nil:
		case typ == "local_agent":
			s = &Sub{ID: id, Kind: "agent", Desc: oneLine(str("description")), Start: time.Now()}
		case typ == "local_bash" && bg:
			kind := "command"
			if i, ok := a.toolIdx[id]; ok && a.Entries[i].Tool == "Monitor" {
				kind = "monitor"
			}
			s = &Sub{ID: id, Kind: kind, Desc: oneLine(str("description")), Start: time.Now()}
		default:
			return false
		}
		s.TaskID = str("task_id")
		s.BG = s.BG || bg
		if i, ok := a.toolIdx[id]; ok && bg {
			a.Entries[i].BG = true
		}
		if a.subs[id] == nil {
			if a.subs == nil {
				a.subs = map[string]*Sub{}
			}
			a.subs[id] = s
			a.subOrder = append(a.subOrder, id)
		}
		return true
	case "task_notification":
		id := str("tool_use_id")
		if s := a.subs[id]; s != nil && !s.BG {
			a.dropSub(id)
			return true
		}
		return false
	case "background_tasks_changed":
		live := map[string]bool{}
		tasks, _ := m["tasks"].([]any)
		for _, t := range tasks {
			if tm, ok := t.(map[string]any); ok {
				id, _ := tm["task_id"].(string)
				live[id] = true
			}
		}
		changed := false
		for id, s := range a.subs {
			if s.BG && s.TaskID != "" && !live[s.TaskID] {
				a.dropSub(id)
				changed = true
			}
		}
		if changed {
			a.settle()
		}
		return changed
	}
	return false
}

func toolResult(m map[string]any) map[string]any {
	if r, ok := m["tool_use_result"].(map[string]any); ok {
		return r
	}
	r, _ := m["toolUseResult"].(map[string]any)
	return r
}

func claudeQuestions(input map[string]any) []Question {
	var qs []Question
	raw, _ := json.Marshal(input["questions"])
	_ = json.Unmarshal(raw, &qs)
	return qs
}

func claudeSummary(name string, in map[string]any) string {
	str := func(k string) string { s, _ := in[k].(string); return s }
	switch name {
	case "Bash":
		return oneLine(str("command"))
	case "Read", "Write", "Edit", "MultiEdit", "NotebookEdit":
		return shortPath(str("file_path") + str("notebook_path"))
	case "Grep", "Glob":
		return oneLine(str("pattern"))
	case "WebFetch":
		return str("url")
	case "WebSearch":
		return oneLine(str("query"))
	case "Task", "Agent":
		return oneLine(str("description"))
	case "Skill":
		return str("skill")
	case "AskUserQuestion":
		return ""
	}
	for _, k := range []string{"description", "command", "file_path", "path", "query", "url", "prompt"} {
		if s := str(k); s != "" {
			return oneLine(s)
		}
	}
	return ""
}

func resultText(c any) string {
	switch v := c.(type) {
	case string:
		return v
	case []any:
		var b strings.Builder
		for _, x := range v {
			if m, ok := x.(map[string]any); ok {
				if t, ok := m["text"].(string); ok {
					b.WriteString(t)
					b.WriteByte('\n')
				}
			}
		}
		return b.String()
	}
	return ""
}

var slugRE = regexp.MustCompile(`[^a-zA-Z0-9]`)

func claudeProjectDir(cwd string) string {
	home, _ := os.UserHomeDir()
	return filepath.Join(home, ".claude", "projects", slugRE.ReplaceAllString(realPath(cwd), "-"))
}

func (claudeDriver) history(a *Agent) {
	f, err := os.Open(filepath.Join(claudeProjectDir(a.Meta.Cwd), a.Meta.ID+".jsonl"))
	if err != nil {
		return
	}
	defer f.Close()
	a.replaying = true
	defer func() { a.replaying = false }()
	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 0, 1<<20), 64<<20)
	for sc.Scan() {
		var m map[string]any
		if json.Unmarshal(sc.Bytes(), &m) != nil {
			continue
		}
		if side, _ := m["isSidechain"].(bool); side {
			continue
		}
		if ts, _ := m["timestamp"].(string); ts != "" {
			if at, err := time.Parse(time.RFC3339, ts); err == nil {
				a.lastAt = at
			}
		}
		switch m["type"] {
		case "assistant":
			claudeApply(a, nil, m)
		case "system":
			if m["subtype"] == "compact_boundary" {
				claudeCompacted(a, m)
			}
		case "user":
			meta, _ := m["isMeta"].(bool)
			summary, _ := m["isCompactSummary"].(bool)
			if meta || summary {
				continue
			}
			msg, _ := m["message"].(map[string]any)
			if t, ok := msg["content"].(string); ok {
				if t = a.replayWidgetReplies(t); t != "" && !strings.HasPrefix(t, "<") {
					a.addEntry(Entry{Kind: EntryUser, Text: t})
				}
				continue
			}
			if e, ok := claudeReplayUser(msg["content"]); ok {
				a.addEntry(e)
				continue
			}
			claudeApply(a, nil, m)
		}
	}
	a.State = Stopped
	a.Activity = ""
}
