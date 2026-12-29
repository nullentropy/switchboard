package driver

import (
	"context"
	"encoding/json"
	"fmt"
	"math"
	"os"
	"slices"
	"strings"
	"time"

	"switchboard/attach"
	"switchboard/host"
	"switchboard/hostd"
)

const blockedTools = "Bash,Edit,MultiEdit,Write,NotebookEdit,ExitPlanMode"

type Claude struct{}

func (Claude) SteersMidTurn() {}

func claudeArgs(m Config, extra []string) []string {
	args := []string{"-p", "--input-format", "stream-json", "--output-format", "stream-json", "--verbose",
		"--replay-user-messages", "--permission-prompt-tool", "stdio"}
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
	if m.ReadOnly {
		args = append(args, "--strict-mcp-config", "--disallowedTools", blockedTools)
	}
	if m.Launched {
		return append(args, "--resume", m.ID)
	}
	return append(args, "--session-id", m.ID)
}

func inContainer(s Session, on string) bool {
	if on == "" {
		return false
	}
	hh, ok := s.Host().(*hostd.Host)
	if !ok {
		return false
	}
	_, docker := hh.Base.(*host.Docker)
	return docker
}

func runsAsRoot(s Session) bool {
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	out, err := host.Output(ctx, s.Host(), host.Cmd{Argv: []string{"id", "-u"}})
	return err == nil && strings.TrimSpace(string(out)) == "0"
}

func (Claude) Launch(s Session) (*Proc, error) {
	m := config(s)
	if err := s.CheckBin("claude"); err != nil {
		return nil, err
	}
	if err := s.ClaudeSignedIn(); err != nil {
		return nil, err
	}
	if m.Mode == "bypassPermissions" && inContainer(s, m.Host) && runsAsRoot(s) {
		return nil, fmt.Errorf("Claude refuses bypass mode as root, and %s runs commands as root; set a user for it in Settings > Hosts, or pick another mode", m.Host)
	}
	extra := s.MCPArgs()
	if m.Host == "" && s.Chrome() {
		extra = append(extra, "--chrome")
	}
	args := claudeArgs(m, extra)
	p, err := StartProc(s, s.Bin("claude"), args, func(p *Proc, line []byte) { claudeLine(s, p, line) })
	if i := slices.Index(args, "--mcp-config"); i >= 0 && i+1 < len(args) && m.Host == "" {
		cfg := args[i+1]
		if err != nil {
			_ = os.Remove(cfg)
		} else {
			go func() { <-p.done; _ = os.Remove(cfg) }()
		}
	}
	return p, err
}

func (Claude) Send(s Session, text string, imgs []attach.Image) error {
	return proc(s).WriteJSON(claudeUserMessage(text, imgs))
}

func claudeControl(s Session, req map[string]any) {
	if p := proc(s); p != nil {
		_ = p.WriteJSON(map[string]any{"type": "control_request", "request_id": NewID(), "request": req})
	}
}

func (Claude) Interrupt(s Session) { claudeControl(s, map[string]any{"subtype": "interrupt"}) }

func (Claude) SetMode(s Session, mode string) {
	claudeControl(s, map[string]any{"subtype": "set_permission_mode", "mode": mode})
}

func (Claude) SetEffort(s Session, effort string) {
	claudeControl(s, map[string]any{"subtype": "apply_flag_settings", "settings": map[string]any{"effortLevel": effort}})
	claudeControl(s, map[string]any{"subtype": "get_settings"})
}

func (Claude) Answer(s Session, p *Ask, allow, always bool, answers map[string]string, reason string) {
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
	if pr := proc(s); pr != nil {
		_ = pr.WriteJSON(map[string]any{"type": "control_response", "response": map[string]any{
			"subtype": "success", "request_id": p.ReqID, "response": resp}})
	}
}

func (Claude) History(s Session) {
	r, err := s.Transcript()
	if err != nil {
		return
	}
	lines := ReadTranscript(r, time.Time{})
	r.Close()
	s.Replay(lines)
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

func claudeApply(s Session, p *Proc, m map[string]any) bool {
	typ, _ := m["type"].(string)
	if parent, _ := m["parent_tool_use_id"].(string); parent != "" {
		return claudeSub(s, parent, m)
	}
	sub, _ := m["subtype"].(string)
	switch typ {
	case "system":
		return claudeSystem(s, p, sub, m)
	case "conversation_reset":
		if !s.Dispatcher() {
			return false
		}
		s.ClearConversation()
		return true
	case "rate_limit_event":
		return false
	case "assistant":
		return claudeAssistant(s, m)
	case "user":
		return claudeUser(s, m)
	case "result":
		return claudeTurnEnd(s, sub, m)
	case "control_response":
		return claudeEffort(s, m)
	case "control_request":
		return claudePermission(s, p, m)
	}
	return false
}

func claudeSystem(s Session, p *Proc, sub string, m map[string]any) bool {
	switch sub {
	case "init":
		if s.Dispatcher() {
			id, _ := m["session_id"].(string)
			s.AdoptSession(id)
		}
		if !s.Replaying() {
			s.Wake()
		}
		if p != nil {
			go p.WriteJSON(map[string]any{"type": "control_request", "request_id": NewID(), "request": map[string]any{"subtype": "get_settings"}})
		}
		s.Live()
		return true
	case "task_started", "task_notification", "background_tasks_changed":
		return claudeTask(s, sub, m)
	case "compact_boundary":
		return claudeCompacted(s, m)
	case "status":
		return claudeStatus(s, m)
	case "thinking_tokens":
		if s.Working() && s.Doing() != "Thinking" && s.Doing() != Compacting {
			s.Think()
			return true
		}
	}
	return false
}

func claudeAssistant(s Session, m map[string]any) bool {
	msg, _ := m["message"].(map[string]any)
	claudeContext(s, msg)
	blocks, _ := msg["content"].([]any)
	for _, b := range blocks {
		blk, _ := b.(map[string]any)
		switch blk["type"] {
		case "text":
			t, _ := blk["text"].(string)
			s.Say(t)
		case "tool_use":
			claudeToolUse(s, blk)
		case "thinking":
			s.Think()
		}
	}
	s.Live()
	return true
}

func claudeToolUse(s Session, blk map[string]any) {
	name, _ := blk["name"].(string)
	id, _ := blk["id"].(string)
	input, _ := blk["input"].(map[string]any)
	if s.WidgetUse(id, name, input) {
		return
	}
	sum := ClaudeSummary(name, input)
	station := ""
	if !s.Replaying() {
		station = claudeStation(name, input)
	}
	s.ToolStart(id, name, sum, station)
	if cmd, _ := input["command"].(string); name == "Bash" {
		s.ShellCommand(id, cmd)
	}
	if name == "AskUserQuestion" {
		s.SetQuestions(id, ClaudeQuestions(input))
	}
	s.SetDiff(id, ClaudeEditDiff(name, input))
	if bg, _ := input["run_in_background"].(bool); bg {
		s.SetBackground(id)
	}
	if (name == "Task" || name == "Agent") && (!s.Replaying() || s.LiveReplay()) {
		s.AddSub(&Sub{ID: id, Kind: "agent", Desc: sum, Start: time.Now()})
	}
}

func claudeUser(s Session, m map[string]any) bool {
	if claudePeerMessage(s, m) {
		return true
	}
	if replay, _ := m["isReplay"].(bool); replay {
		return !s.Replaying() && s.Consumed()
	}
	msg, _ := m["message"].(map[string]any)
	blocks, _ := msg["content"].([]any)
	changed := false
	for _, b := range blocks {
		blk, _ := b.(map[string]any)
		if blk["type"] != "tool_result" {
			continue
		}
		if claudeToolResult(s, m, blk) {
			changed = true
		}
	}
	return changed
}

func claudeToolResult(s Session, m, blk map[string]any) bool {
	id, _ := blk["tool_use_id"].(string)
	text := resultText(blk["content"])
	if sb := s.Sub(id); sb != nil {
		tur, _ := m["tool_use_result"].(map[string]any)
		if async, _ := tur["isAsync"].(bool); async {
			sb.BG = true
		}
		if id, _ := tur["agentId"].(string); id != "" {
			sb.Agent = id
		}
		if _, out, ok := strings.Cut(text, "Output is being written to: "); ok && strings.TrimSpace(out) != "" {
			sb.Out = strings.TrimSuffix(strings.Fields(out)[0], ".")
		}
		if !sb.BG {
			s.DropSub(id)
		}
	}
	isErr, _ := blk["is_error"].(bool)
	if !isErr {
		s.SetDiff(id, ClaudePatchDiff(toolResult(m)))
	}
	return s.WidgetResult(id, text, isErr) || s.ToolEnd(id, text, isErr)
}

func claudeTurnEnd(s Session, sub string, m map[string]any) bool {
	claudeWindow(s, m)
	if c, ok := m["total_cost_usd"].(float64); ok {
		s.SetCost(c)
	}
	errText := ""
	if isErr, _ := m["is_error"].(bool); isErr {
		errText, _ = m["result"].(string)
		if errText == "" {
			errText = sub
		}
	}
	if s.WaitLimit(errText) {
		return true
	}
	s.TurnEnd(errText)
	return true
}

func claudeEffort(s Session, m map[string]any) bool {
	resp, _ := m["response"].(map[string]any)
	settings, _ := resp["response"].(map[string]any)
	applied, _ := settings["applied"].(map[string]any)
	effort, _ := applied["effort"].(string)
	if effort == "" || effort == s.EffortSeen() {
		return false
	}
	s.SetEffortSeen(effort)
	return true
}

func claudePermission(s Session, p *Proc, m map[string]any) bool {
	id, _ := m["request_id"].(string)
	req, _ := m["request"].(map[string]any)
	if req["subtype"] != "can_use_tool" {
		go p.WriteJSON(map[string]any{"type": "control_response", "response": map[string]any{
			"subtype": "error", "request_id": id, "error": fmt.Sprintf("switchboard does not handle %v", req["subtype"])}})
		return false
	}
	name, _ := req["tool_name"].(string)
	input, _ := req["input"].(map[string]any)
	pd := Ask{ReqID: id, Tool: name, Input: input, Summary: ClaudeSummary(name, input)}
	pd.Suggestions, _ = req["permission_suggestions"].([]any)
	pd.CanAlways = len(pd.Suggestions) > 0
	if name == "AskUserQuestion" {
		pd.Questions = ClaudeQuestions(input)
	}
	s.Ask(pd)
	return true
}

func claudeSub(s Session, parent string, m map[string]any) bool {
	sb := s.Sub(parent)
	if sb == nil {
		return false
	}
	if m["type"] == "user" && !s.Replaying() {
		s.ChangesSoon()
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
			sb.Activity = strings.TrimSpace(name + " " + ClaudeSummary(name, input))
		}
	}
	return true
}

func claudeTask(s Session, sub string, m map[string]any) bool {
	if s.Replaying() && !s.LiveReplay() {
		return false
	}
	if owned, _ := m["owned_by_subagent"].(bool); owned {
		return false
	}
	str := func(k string) string { v, _ := m[k].(string); return v }
	switch sub {
	case "task_started":
		id, typ := str("tool_use_id"), str("task_type")
		bg, _ := m["is_backgrounded"].(bool)
		sb := s.Sub(id)
		switch {
		case id == "":
			return false
		case sb != nil:
		case typ == "local_agent":
			sb = &Sub{ID: id, Kind: "agent", Desc: OneLine(str("description")), Start: time.Now()}
		case typ == "local_bash" && bg:
			kind := "command"
			tool, text, ok := s.Tool(id)
			if ok && tool == "Monitor" {
				kind = "monitor"
			}
			sb = &Sub{ID: id, Kind: kind, Desc: OneLine(str("description")), Start: time.Now()}
			if ok {
				sb.Cmd = text
			}
		default:
			return false
		}
		sb.TaskID = str("task_id")
		sb.BG = sb.BG || bg
		if bg {
			s.SetBackground(id)
		}
		if s.Sub(id) == nil {
			s.AddSub(sb)
			s.SubStarted(sb)
		}
		return true
	case "task_notification":
		id := str("tool_use_id")
		sb := s.Sub(id)
		if sb != nil && !sb.BG {
			s.DropSub(id)
			return true
		}
		if sb != nil && !s.Replaying() && s.Background() {
			s.Wake()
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
		for id, sb := range s.Subs() {
			if sb.BG && sb.TaskID != "" && !live[sb.TaskID] {
				s.DropSub(id)
				changed = true
			}
		}
		if changed {
			s.Settle()
		}
		return changed
	}
	return false
}

func claudeLine(s Session, p *Proc, line []byte) {
	var msg map[string]any
	if err := json.Unmarshal(line, &msg); err != nil {
		p.unreadable(line, err)
		return
	}
	if parent, _ := msg["parent_tool_use_id"].(string); parent == "" && msg["type"] == "rate_limit_event" {
		claudeLimits(s, msg)
	}
	s.Event(func() bool { return claudeApply(s, p, msg) })
}

func toolResult(m map[string]any) map[string]any {
	if r, ok := m["tool_use_result"].(map[string]any); ok {
		return r
	}
	r, _ := m["toolUseResult"].(map[string]any)
	return r
}

func ClaudeQuestions(input map[string]any) []Question {
	var qs []Question
	if raw, err := json.Marshal(input["questions"]); err == nil {
		readJSON("claude questions", raw, &qs)
	}
	return qs
}

func ClaudeSummary(name string, in map[string]any) string {
	str := func(k string) string { s, _ := in[k].(string); return s }
	switch name {
	case "Bash":
		return OneLine(str("command"))
	case "Read", "Write", "Edit", "MultiEdit", "NotebookEdit":
		return ShortPath(str("file_path") + str("notebook_path"))
	case "Grep", "Glob":
		return OneLine(str("pattern"))
	case "WebFetch":
		return str("url")
	case "WebSearch":
		return OneLine(str("query"))
	case "Task", "Agent":
		return OneLine(str("description"))
	case "Skill":
		return str("skill")
	case "AskUserQuestion":
		return ""
	}
	for _, k := range []string{"description", "command", "file_path", "path", "query", "url", "prompt"} {
		if s := str(k); s != "" {
			return OneLine(s)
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

func ClaudeReplayLine(s Session, m map[string]any) {
	switch m["type"] {
	case "assistant":
		claudeApply(s, nil, m)
	case "system":
		if m["subtype"] == "compact_boundary" {
			claudeCompacted(s, m)
		}
	case "user":
		if claudePeerMessage(s, m) {
			return
		}
		meta, _ := m["isMeta"].(bool)
		summary, _ := m["isCompactSummary"].(bool)
		if meta || summary {
			return
		}
		msg, _ := m["message"].(map[string]any)
		if t, ok := msg["content"].(string); ok {
			if t = s.ReplayWidgetReplies(t); t != "" && !strings.HasPrefix(t, "<") {
				s.AddUser(t, nil)
			}
			return
		}
		if text, imgs, ok := claudeReplayUser(msg["content"]); ok {
			s.AddUser(text, imgs)
			return
		}
		claudeApply(s, nil, m)
	case "attachment":
		att, _ := m["attachment"].(map[string]any)
		if att["type"] == "queued_command" && claudePeerMessage(s, att) {
			return
		}
		if att["type"] != "queued_command" || att["commandMode"] != "prompt" {
			return
		}
		if t, ok := att["prompt"].(string); ok {
			if t = s.ReplayWidgetReplies(t); t != "" && !strings.HasPrefix(t, "<") {
				s.AddUser(t, nil)
			}
		} else if text, imgs, ok := claudeReplayUser(att["prompt"]); ok {
			s.AddUser(text, imgs)
		}
	}
}

func claudePeerMessage(s Session, m map[string]any) bool {
	origin, _ := m["origin"].(map[string]any)
	if origin["kind"] != "peer" {
		return false
	}
	name, _ := origin["name"].(string)
	body, _ := origin["body"].(string)
	if name == "" {
		name, _ = origin["from"].(string)
	}
	s.Peer(name, body)
	return true
}

func claudeStatus(s Session, m map[string]any) bool {
	on := m["status"] == "compacting"
	if s.Replaying() || on == (s.Doing() == Compacting) {
		return false
	}
	if on {
		s.SetDoing(Compacting)
		return true
	}
	s.Think()
	return true
}

func claudeCompacted(s Session, m map[string]any) bool {
	meta, _ := m["compact_metadata"].(map[string]any)
	pre, _ := meta["pre_tokens"].(float64)
	post, _ := meta["post_tokens"].(float64)
	if meta == nil {
		meta, _ = m["compactMetadata"].(map[string]any)
		pre, _ = meta["preTokens"].(float64)
		post, _ = meta["postTokens"].(float64)
	}
	text := "Compacted the conversation"
	if pre > 0 && post > 0 {
		text = fmt.Sprintf("%s from %dk to %dk tokens", text, int(pre)/1000, int(post)/1000)
		s.SetContextUsed(int(post))
	}
	s.AddNote(text)
	return true
}

func unixTime(v any) time.Time {
	if f, ok := v.(float64); ok && f > 0 {
		return time.Unix(int64(f), 0)
	}
	return time.Time{}
}

func claudeLimits(s Session, m map[string]any) {
	info, _ := m["rate_limit_info"].(map[string]any)
	wins, _ := info["unifiedWindows"].(map[string]any)
	if wins == nil {
		return
	}
	var l Limits
	if w, ok := wins["five_hour"].(map[string]any); ok {
		if u, ok := w["utilization"].(float64); ok {
			v := math.Round(u*1000) / 10
			l.Five = &v
		}
		if t := unixTime(w["resetsAt"]); !t.IsZero() {
			l.FiveResets = t
		}
	}
	if w, ok := wins["seven_day"].(map[string]any); ok {
		if u, ok := w["utilization"].(float64); ok {
			v := math.Round(u*1000) / 10
			l.Week = &v
		}
		if t := unixTime(w["resetsAt"]); !t.IsZero() {
			l.WeekResets = t
		}
	}
	s.Limits(l)
}

func claudeContext(s Session, msg map[string]any) {
	u, _ := msg["usage"].(map[string]any)
	if u == nil {
		return
	}
	n := 0
	for _, k := range []string{"input_tokens", "cache_creation_input_tokens", "cache_read_input_tokens"} {
		if f, ok := u[k].(float64); ok {
			n += int(f)
		}
	}
	if n > 0 {
		s.SetContextUsed(n)
	}
}

func claudeWindow(s Session, m map[string]any) {
	mu, _ := m["modelUsage"].(map[string]any)
	most, window, found := -1.0, 0, false
	for _, v := range mu {
		e, _ := v.(map[string]any)
		in, _ := e["inputTokens"].(float64)
		cr, _ := e["cacheReadInputTokens"].(float64)
		cc, _ := e["cacheCreationInputTokens"].(float64)
		if w, ok := e["contextWindow"].(float64); ok && in+cr+cc > most {
			most = in + cr + cc
			window, found = int(w), true
		}
	}
	if found {
		s.SetContextWindow(window)
	}
}
