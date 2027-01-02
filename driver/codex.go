package driver

import (
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"switchboard/attach"
	"switchboard/hostd"
)

type Codex struct {
	files map[string]string
}

type codexAsk struct {
	id      json.RawMessage
	method  string
	qids    map[string]string
	granted any
}

func codexPolicy(mode string) (string, string, map[string]any) {
	switch mode {
	case "plan":
		return "on-request", "read-only", map[string]any{"type": "readOnly", "networkAccess": false}
	case "bypassPermissions":
		return "never", "danger-full-access", map[string]any{"type": "dangerFullAccess"}
	case "acceptEdits", "auto":
		return "on-request", "workspace-write", codexWorkspace()
	}
	return "untrusted", "workspace-write", codexWorkspace()
}

func codexWorkspace() map[string]any {
	return map[string]any{"type": "workspaceWrite", "writableRoots": []string{}, "networkAccess": false,
		"excludeTmpdirEnvVar": false, "excludeSlashTmp": false}
}

func codexPolicyFor(s Session, m Config) (string, map[string]any) {
	if m.ReadOnly {
		return "never", map[string]any{"type": "readOnly", "networkAccess": false}
	}
	approval, _, sandbox := codexPolicy(m.Mode)
	if sandbox["type"] == "workspaceWrite" && inContainer(s, m.Host) {
		sandbox = map[string]any{"type": "dangerFullAccess"}
	}
	return approval, sandbox
}

func codexReviewer(m Config) string {
	if m.Mode == "auto" && !m.ReadOnly {
		return "auto_review"
	}
	return "user"
}

func codexStartParams(s Session, m Config, mcpURL string) map[string]any {
	approval, sandbox, _ := codexPolicy(m.Mode)
	if m.ReadOnly {
		approval, sandbox = "never", "read-only"
	} else if sandbox == "workspace-write" && inContainer(s, m.Host) {
		sandbox = "danger-full-access"
	}
	params := map[string]any{"cwd": m.Cwd, "approvalPolicy": approval, "approvalsReviewer": codexReviewer(m), "sandbox": sandbox}
	if m.Model != "" {
		params["model"] = m.Model
	}
	cfg := map[string]any{}
	if m.Effort != "" {
		cfg["model_reasoning_effort"] = m.Effort
	}
	if mcpURL != "" {
		cfg["mcp_servers"] = map[string]any{"switchboard": map[string]any{"url": mcpURL}}
	}
	if len(cfg) > 0 {
		params["config"] = cfg
	}
	return params
}

func codexParams(s Session, m Config, mcpURL string) map[string]any {
	params := codexStartParams(s, m, mcpURL)
	cfg, ok := params["config"].(map[string]any)
	if !s.Dispatcher() {
		s.NoteMemoryTool(mcpURL != "")
	}
	instr := s.Instructions(mcpURL != "")
	if prefs := s.Preferences(); prefs != "" {
		instr = strings.TrimSpace(instr + "\n\n" + prefs)
	}
	if instr != "" {
		if !ok {
			cfg = map[string]any{}
			params["config"] = cfg
		}
		cfg["developer_instructions"] = instr
	}
	return params
}

func (d *Codex) Launch(s Session) (*Proc, error) {
	m := config(s)
	if err := s.CheckBin("codex"); err != nil {
		return nil, err
	}
	mcpURL := s.MCPURL()
	if s.Dispatcher() && mcpURL == "" {
		return nil, errors.New("Codex could not connect to the dispatcher tool server")
	}
	p, err := StartProc(s, s.Bin("codex"), []string{"app-server"}, func(p *Proc, line []byte) {
		if msg, ok := p.route(line); ok {
			d.handle(s, p, msg)
		}
	})
	if err != nil {
		return nil, err
	}
	fail := func(err error) (*Proc, error) {
		p.Stop()
		return nil, err
	}
	if _, err := p.call("initialize", map[string]any{"clientInfo": map[string]any{"name": "switchboard", "title": "Switchboard", "version": "0.1"}}, 30*time.Second); err != nil {
		return fail(err)
	}
	_ = p.notify("initialized", nil)
	if raw, err := p.call("account/read", map[string]any{"refreshToken": false}, 30*time.Second); err == nil {
		var acct struct {
			Account       any  `json:"account"`
			RequiresLogin bool `json:"requiresOpenaiAuth"`
		}
		readJSON("codex account/read", raw, &acct)
		if acct.RequiresLogin && acct.Account == nil {
			return fail(errors.New(s.LoginHint("Codex", "codex", "login --device-auth", "codex login")))
		}
	}
	go func() {
		if raw, err := p.call("account/rateLimits/read", nil, 30*time.Second); err == nil {
			codexLimits(s, raw)
		}
	}()
	params := codexParams(s, m, mcpURL)
	method := "thread/start"
	if m.Thread != "" {
		method = "thread/resume"
		params["threadId"] = m.Thread
	}
	raw, err := p.call(method, params, 60*time.Second)
	if err != nil {
		return fail(fmt.Errorf("start a Codex thread: %w", err))
	}
	var res struct {
		Thread struct {
			ID    string `json:"id"`
			Turns []struct {
				Items []map[string]any `json:"items"`
			} `json:"turns"`
		} `json:"thread"`
		Effort string `json:"reasoningEffort"`
	}
	if err := json.Unmarshal(raw, &res); err != nil || res.Thread.ID == "" {
		return fail(fmt.Errorf("Codex returned no thread"))
	}
	s.Lock()
	s.SetThread(res.Thread.ID)
	s.SetEffortSeen(res.Effort)
	if restore := s.StashCodex(len(res.Thread.Turns) > 0); restore != nil {
		s.SetReplaying(true)
		for _, t := range res.Thread.Turns {
			for _, it := range t.Items {
				d.item(s, it, true)
			}
		}
		s.SetReplaying(false)
		restore()
	}
	s.Unlock()
	go s.Save()
	return p, nil
}

func (d *Codex) Send(s Session, text string, imgs []attach.Image) error {
	s.Lock()
	m, p := s.Config(), s.Proc()
	s.Unlock()
	effort, thread := m.Effort, m.Thread
	approval, sandbox := codexPolicyFor(s, m)
	input, err := codexInputWith(text, imgs, func(im attach.Image) (string, error) {
		if m.Host != "" {
			return remoteImageFile(s.Host(), im)
		}
		return imageFile(imageDir(), im)
	})
	if err != nil {
		return err
	}
	params := map[string]any{"threadId": thread, "approvalPolicy": approval, "approvalsReviewer": codexReviewer(m), "sandboxPolicy": sandbox, "input": input}
	if effort != "" {
		params["effort"] = effort
	}
	raw, err := p.call("turn/start", params, 60*time.Second)
	if err != nil {
		return err
	}
	var res struct {
		Turn struct {
			ID string `json:"id"`
		} `json:"turn"`
	}
	readJSON("codex turn/start", raw, &res)
	s.Lock()
	if s.Turn() == "" && !s.Done() {
		s.SetTurn(res.Turn.ID)
	}
	if effort != "" {
		s.SetEffortSeen(effort)
	}
	s.Unlock()
	return nil
}

func (p *Proc) CanSteerCodex() bool {
	return p != nil && !p.noSteer.Load() && !p.muted.Load()
}

func (p *Proc) SteerCodex(thread, turn, text string) (accepted bool, uncertain error) {
	if thread == "" || turn == "" || !p.CanSteerCodex() {
		return false, nil
	}
	input, _ := codexInputWith(text, nil, nil)
	raw, err := p.call("turn/steer", map[string]any{
		"threadId": thread, "expectedTurnId": turn, "input": input,
	}, 10*time.Second)
	if err != nil {
		var rejection *rpcError
		if errors.As(err, &rejection) {
			switch rejection.Code {
			case -32601:
				p.noSteer.Store(true)
				return false, nil
			case -32600, -32602:
				return false, nil
			}
		}
		return false, err
	}
	var reply struct {
		TurnID string `json:"turnId"`
	}
	if json.Unmarshal(raw, &reply) != nil || reply.TurnID != turn {
		return false, errors.New("unexpected turn/steer acknowledgment")
	}
	return true, nil
}

func (d *Codex) Interrupt(s Session) {
	s.Lock()
	thread, turn, p := s.Config().Thread, s.Turn(), s.Proc()
	s.Unlock()
	if p != nil && turn != "" {
		go p.call("turn/interrupt", map[string]any{"threadId": thread, "turnId": turn}, 30*time.Second)
	}
}

func (d *Codex) SetMode(s Session, mode string) {}

func (d *Codex) SetEffort(s Session, effort string) {}

func (d *Codex) History(s Session) {}

func codexCommand(c string) string {
	for _, sh := range []string{"/bin/zsh -lc ", "/bin/bash -lc ", "bash -lc ", "zsh -lc ", "sh -c "} {
		if strings.HasPrefix(c, sh) {
			c = strings.Trim(strings.TrimPrefix(c, sh), `'"`)
			break
		}
	}
	return c
}

func (d *Codex) toolOf(it map[string]any) (name, sum, station string) {
	str := func(k string) string { s, _ := it[k].(string); return s }
	switch str("type") {
	case "commandExecution":
		cmd := codexCommand(str("command"))
		if acts, _ := it["commandActions"].([]any); len(acts) == 1 {
			act, _ := acts[0].(map[string]any)
			path, _ := act["path"].(string)
			switch act["type"] {
			case "read":
				return "Read", ShortPath(path), "Read"
			case "search":
				q, _ := act["query"].(string)
				return "Grep", OneLine(q), "Read"
			case "listFiles":
				return "Glob", ShortPath(path), "Read"
			}
		}
		return "Bash", OneLine(cmd), commandStation(cmd)
	case "fileChange":
		var paths []string
		changes, _ := it["changes"].([]any)
		for _, c := range changes {
			ch, _ := c.(map[string]any)
			p, _ := ch["path"].(string)
			paths = append(paths, ShortPath(p))
		}
		s := strings.Join(paths, ", ")
		if d.files == nil {
			d.files = map[string]string{}
		}
		d.files[str("id")] = s
		return "Edit", OneLine(s), "Code"
	case "mcpToolCall":
		return str("server") + "." + str("tool"), "", "Run"
	case "webSearch":
		return "WebSearch", OneLine(str("query")), "Read"
	}
	return "", "", ""
}

func (d *Codex) item(s Session, it map[string]any, done bool) bool {
	typ, _ := it["type"].(string)
	id, _ := it["id"].(string)
	switch typ {
	case "agentMessage":
		if done {
			t, _ := it["text"].(string)
			s.Say(t)
		}
		return done
	case "userMessage":
		if s.Replaying() && done {
			content, _ := it["content"].([]any)
			for _, c := range content {
				cm, _ := c.(map[string]any)
				if t, _ := cm["text"].(string); t != "" {
					s.AddUser(t, nil)
				}
			}
		}
		return false
	case "reasoning":
		if !done {
			s.Think()
		}
		return !done
	}
	name, sum, station := d.toolOf(it)
	if name == "" {
		return false
	}
	if _, _, ok := s.Tool(id); !ok {
		s.ToolStart(id, name, sum, station)
	}
	if !done {
		return true
	}
	status, _ := it["status"].(string)
	detail, _ := it["aggregatedOutput"].(string)
	if typ == "fileChange" {
		changes, _ := it["changes"].([]any)
		if ds := CodexChangeDiffs(changes); len(ds) > 0 {
			s.SetDiff(id, ds)
		} else {
			var b strings.Builder
			for _, c := range changes {
				ch, _ := c.(map[string]any)
				diff, _ := ch["diff"].(string)
				b.WriteString(diff)
			}
			detail = b.String()
		}
	}
	if e, ok := it["error"].(map[string]any); ok {
		detail, _ = e["message"].(string)
	}
	if status == "declined" {
		detail = "Declined"
	}
	s.ToolEnd(id, detail, status == "failed" || status == "declined")
	return true
}

func (d *Codex) handle(s Session, p *Proc, msg rpcMsg) {
	var params map[string]any
	readJSON("codex "+msg.Method, msg.Params, &params)
	if len(msg.ID) > 0 {
		d.request(s, p, msg, params)
		return
	}
	thread := config(s).Thread
	if t, _ := params["threadId"].(string); t != "" && thread != "" && t != thread {
		return
	}
	switch msg.Method {
	case "account/rateLimits/updated":
		codexLimits(s, msg.Params)
	case "thread/tokenUsage/updated":
		s.Event(func() bool { return codexContext(s, params) })
	case "item/started", "item/completed":
		it, _ := params["item"].(map[string]any)
		s.Event(func() bool { return d.item(s, it, msg.Method == "item/completed") })
	case "turn/started":
		turn, _ := params["turn"].(map[string]any)
		id, _ := turn["id"].(string)
		s.Event(func() bool { s.SetTurn(id); s.Live(); return true })
	case "turn/completed":
		turn, _ := params["turn"].(map[string]any)
		errText := ""
		if turn["status"] == "failed" {
			if e, ok := turn["error"].(map[string]any); ok {
				errText, _ = e["message"].(string)
			}
			if errText == "" {
				errText = "The turn failed."
			}
		}
		s.Event(func() bool { s.TurnEnd(errText); return true })
	}
}

func (d *Codex) request(s Session, p *Proc, msg rpcMsg, params map[string]any) {
	str := func(k string) string { s, _ := params[k].(string); return s }
	ask := &codexAsk{id: msg.ID, method: msg.Method}
	a := Ask{ReqID: string(msg.ID), raw: ask}
	switch msg.Method {
	case "item/commandExecution/requestApproval":
		cmd := codexCommand(str("command"))
		a.Tool, a.Summary, a.Input, a.CanAlways = "Bash", OneLine(cmd), map[string]any{"command": cmd}, true
	case "item/fileChange/requestApproval":
		s.Lock()
		files := d.files[str("itemId")]
		s.Unlock()
		if files == "" {
			files = str("grantRoot")
		}
		a.Tool, a.Summary, a.CanAlways = "Edit", files, true
	case "execCommandApproval":
		var parts []string
		cmd, _ := params["command"].([]any)
		for _, c := range cmd {
			s, _ := c.(string)
			parts = append(parts, s)
		}
		a.Tool, a.Summary, a.CanAlways = "Bash", OneLine(strings.Join(parts, " ")), true
	case "applyPatchApproval":
		a.Tool, a.Summary, a.CanAlways = "Edit", OneLine(str("reason")), true
	case "item/permissions/requestApproval":
		a.Tool, a.Summary = "Permissions", OneLine(str("reason"))
		ask.granted = params["permissions"]
	case "item/tool/requestUserInput":
		qs, _ := params["questions"].([]any)
		ask.qids = map[string]string{}
		for _, q := range qs {
			qm, _ := q.(map[string]any)
			text, _ := qm["question"].(string)
			header, _ := qm["header"].(string)
			id, _ := qm["id"].(string)
			ask.qids[text] = id
			question := Question{Question: text, Header: header}
			opts, _ := qm["options"].([]any)
			for _, o := range opts {
				om, _ := o.(map[string]any)
				l, _ := om["label"].(string)
				desc, _ := om["description"].(string)
				question.Options = append(question.Options, Option{Label: l, Description: desc})
			}
			a.Questions = append(a.Questions, question)
		}
		a.Tool = "AskUserQuestion"
	case "mcpServer/elicitation/request":
		_ = p.reply(msg.ID, map[string]any{"action": "decline", "content": nil, "_meta": nil})
		return
	default:
		_ = p.replyError(msg.ID, "switchboard does not handle "+msg.Method)
		return
	}
	s.Event(func() bool { s.Ask(a); return true })
}

func (d *Codex) Answer(s Session, a *Ask, allow, always bool, answers map[string]string, reason string) {
	ask, _ := a.raw.(*codexAsk)
	p := proc(s)
	if ask == nil || p == nil {
		return
	}
	var result any
	switch ask.method {
	case "item/commandExecution/requestApproval", "item/fileChange/requestApproval":
		dec := "decline"
		if allow {
			dec = "accept"
			if always {
				dec = "acceptForSession"
			}
		}
		result = map[string]any{"decision": dec}
	case "execCommandApproval", "applyPatchApproval":
		if reason == "" {
			reason = "The user declined this."
		}
		var dec any = map[string]any{"denied": map[string]any{"rejection": reason}}
		if allow {
			dec = "approved"
			if always {
				dec = "approved_for_session"
			}
		}
		result = map[string]any{"decision": dec}
	case "item/permissions/requestApproval":
		perms := map[string]any{}
		if allow {
			if g, ok := ask.granted.(map[string]any); ok {
				for k, v := range g {
					if v != nil {
						perms[k] = v
					}
				}
			}
		}
		result = map[string]any{"permissions": perms, "scope": "turn"}
	case "item/tool/requestUserInput":
		out := map[string]any{}
		for q, ans := range answers {
			if id := ask.qids[q]; id != "" {
				out[id] = map[string]any{"answers": strings.Split(ans, ", ")}
			}
		}
		result = map[string]any{"answers": out}
	}
	_ = p.reply(ask.id, result)
}

func codexLimits(s Session, raw json.RawMessage) {
	if l, ok := CodexLimits(raw); ok {
		s.Limits(l)
	}
}

func CodexLimits(raw json.RawMessage) (Limits, bool) {
	type window struct {
		UsedPercent *float64 `json:"usedPercent"`
		Mins        int      `json:"windowDurationMins"`
		ResetsAt    int64    `json:"resetsAt"`
	}
	var r struct {
		RateLimits struct {
			Primary   *window `json:"primary"`
			Secondary *window `json:"secondary"`
		} `json:"rateLimits"`
	}
	if json.Unmarshal(raw, &r) != nil {
		return Limits{}, false
	}
	var l Limits
	for i, w := range []*window{r.RateLimits.Primary, r.RateLimits.Secondary} {
		if w == nil || w.UsedPercent == nil {
			continue
		}
		week := w.Mins > 24*60 || (w.Mins == 0 && i == 1)
		var reset time.Time
		if w.ResetsAt > 0 {
			reset = time.Unix(w.ResetsAt, 0)
		}
		used := *w.UsedPercent
		if week {
			l.Week = &used
			if !reset.IsZero() {
				l.WeekResets = reset
			}
		} else {
			l.Five = &used
			if !reset.IsZero() {
				l.FiveResets = reset
			}
		}
	}
	return l, true
}

func codexContext(s Session, params map[string]any) bool {
	tu, _ := params["tokenUsage"].(map[string]any)
	last, _ := tu["last"].(map[string]any)
	total, ok := last["totalTokens"].(float64)
	if !ok {
		return false
	}
	s.SetContextUsed(int(total))
	if w, ok := tu["modelContextWindow"].(float64); ok && w > 0 {
		s.SetContextWindow(int(w))
	}
	return true
}

func (d *Codex) ReplayThread(s Session, lines []hostd.LogLine) {
	ids := map[string]bool{}
	for _, l := range lines {
		var m struct {
			ID     json.RawMessage `json:"id"`
			Method string          `json:"method"`
		}
		if json.Unmarshal(l.Data, &m) != nil {
			continue
		}
		if l.In && (m.Method == "thread/start" || m.Method == "thread/resume") {
			ids[string(m.ID)] = true
			continue
		}
		if l.In || m.Method != "" || !ids[string(m.ID)] {
			continue
		}
		var res struct {
			Result struct {
				Thread struct {
					Turns []struct {
						Items []map[string]any `json:"items"`
					} `json:"turns"`
				} `json:"thread"`
			} `json:"result"`
		}
		if json.Unmarshal(l.Data, &res) != nil {
			continue
		}
		s.SetReplaying(true)
		for _, t := range res.Result.Thread.Turns {
			for _, it := range t.Items {
				d.item(s, it, true)
			}
		}
		s.SetReplaying(false)
		s.ForgetTools()
		return
	}
}
