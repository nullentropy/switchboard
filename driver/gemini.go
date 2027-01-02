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

const geminiIntro = "[Switchboard session instructions]\n"
const geminiNoPreferences = "No Switchboard preferences apply to this session."
const geminiIntroEnd = "\n[/Switchboard session instructions]"

func (d *Gemini) replayText(text string) string {
	if rest, ok := strings.CutPrefix(text, geminiIntro); ok {
		if instructions, message, ok := strings.Cut(rest, geminiIntroEnd+"\n\n"); ok {
			d.hadPreferences = instructions != geminiNoPreferences
			return message
		}
	}
	return text
}

type Gemini struct {
	msg            strings.Builder
	loading        bool
	hadPreferences bool
	intro          string
}

type geminiAsk struct {
	id      json.RawMessage
	options []map[string]any
}

func geminiMode(mode string) string {
	switch mode {
	case "acceptEdits", "auto":
		return "autoEdit"
	case "plan":
		return "plan"
	case "bypassPermissions":
		return "yolo"
	}
	return "default"
}

func geminiServers(url string, http bool) []any {
	if url == "" || !http {
		return []any{}
	}
	return []any{map[string]any{"type": "http", "name": "switchboard", "url": url, "headers": []any{}}}
}

func (d *Gemini) Launch(s Session) (*Proc, error) {
	m := config(s)
	if err := s.CheckBin("gemini"); err != nil {
		return nil, err
	}
	args := []string{"--acp"}
	if m.Model != "" {
		args = append(args, "-m", m.Model)
	}
	mcpURL := s.MCPURL()
	p, err := StartProc(s, s.Bin("gemini"), args, func(p *Proc, line []byte) {
		if msg, ok := p.route(line); ok {
			d.handle(s, p, msg)
		}
	})
	if err != nil {
		return nil, err
	}
	p.rpcTag = true
	fail := func(err error) (*Proc, error) {
		p.Stop()
		return nil, err
	}
	raw, err := p.call("initialize", map[string]any{"protocolVersion": 1, "clientCapabilities": map[string]any{},
		"clientInfo": map[string]any{"name": "switchboard", "version": "0.1"}}, 60*time.Second)
	if err != nil {
		return fail(err)
	}
	var caps struct {
		Agent struct {
			MCP struct {
				HTTP bool `json:"http"`
			} `json:"mcpCapabilities"`
		} `json:"agentCapabilities"`
	}
	readJSON("gemini initialize", raw, &caps)
	servers := geminiServers(mcpURL, caps.Agent.MCP.HTTP)
	if s.Dispatcher() && len(servers) == 0 {
		return fail(errors.New("Gemini needs an HTTP MCP connection to run the dispatcher. Check the host connection and Gemini CLI support for HTTP MCP"))
	}
	session := m.Thread
	hadPreferences := false
	if session != "" {
		s.Lock()
		restore := s.Stash()
		s.SetReplaying(true)
		d.loading = true
		d.hadPreferences = false
		s.Unlock()
		_, err := p.call("session/load", map[string]any{"sessionId": session, "cwd": m.Cwd, "mcpServers": servers}, 120*time.Second)
		s.Lock()
		d.flush(s)
		d.loading = false
		hadPreferences = err == nil && d.hadPreferences
		s.SetReplaying(false)
		restore()
		s.Unlock()
		if err != nil {
			session = ""
		}
	}
	if session == "" {
		raw, err := p.call("session/new", map[string]any{"cwd": m.Cwd, "mcpServers": servers}, 120*time.Second)
		if err != nil {
			if strings.Contains(err.Error(), "missing or not configured") || strings.Contains(err.Error(), "auth") {
				if m.Host != "" {
					return fail(fmt.Errorf("Gemini is not logged in on %s. Run `%s` in a terminal once to log in, or set GEMINI_API_KEY in the host's shell profile, then send again.", m.Host, s.Terminal("gemini")))
				}
				return fail(errors.New("Gemini is not logged in. Run `gemini` in a terminal once to log in, or set GEMINI_API_KEY, then send again."))
			}
			return fail(fmt.Errorf("start a Gemini session: %w", err))
		}
		var res struct {
			SessionID string `json:"sessionId"`
		}
		if !readJSON("gemini session/new", raw, &res) || res.SessionID == "" {
			return fail(errors.New("Gemini returned no session"))
		}
		session = res.SessionID
		d.intro = s.Instructions(len(servers) > 0)
	} else {
		d.intro = ""
	}
	if prefs := s.Preferences(); prefs != "" {
		d.intro = geminiIntro + strings.TrimSpace(d.intro+"\n\n"+prefs) + geminiIntroEnd
	} else if hadPreferences && m.Host == "" {
		d.intro = geminiIntro + geminiNoPreferences + geminiIntroEnd
	}
	s.NoteMemoryTool(len(servers) > 0)
	s.Lock()
	s.SetThread(session)
	s.Unlock()
	go s.Save()
	if mode := geminiMode(m.Mode); mode != "default" {
		if _, err := p.call("session/set_mode", map[string]any{"sessionId": session, "modeId": mode}, 30*time.Second); err != nil {
			if m.ReadOnly {
				return fail(errors.New("Gemini would not switch to plan mode, so this conversation could edit files. It was not started."))
			}
			s.Event(func() bool {
				s.AddError("Gemini would not switch to " + mode + " here, so it asks first. Gemini only allows that mode in a folder you have trusted in the gemini CLI.")
				return true
			})
		}
	}
	return p, nil
}

func (d *Gemini) Send(s Session, text string, imgs []attach.Image) error {
	s.Lock()
	session, p := s.Config().Thread, s.Proc()
	s.Unlock()
	if d.intro != "" {
		text, d.intro = d.intro+"\n\n"+text, ""
	}
	prompt := geminiPrompt(text, imgs)
	go func() {
		raw, err := p.call("session/prompt", map[string]any{"sessionId": session,
			"prompt": prompt}, 24*time.Hour)
		d.promptDone(s, raw, err)
	}()
	return nil
}

func (d *Gemini) promptDone(s Session, raw json.RawMessage, err error) {
	var res struct {
		StopReason string `json:"stopReason"`
	}
	readJSON("gemini session/prompt", raw, &res)
	s.Event(func() bool {
		d.flush(s)
		errText := ""
		switch {
		case err != nil && errors.Is(err, errExited):
			return false
		case err != nil:
			errText = err.Error()
		case res.StopReason == "max_tokens":
			errText = "Gemini ran out of context."
		case res.StopReason == "max_turn_requests":
			errText = "Gemini stopped after too many steps in one turn."
		case res.StopReason == "refusal":
			errText = "Gemini refused."
		}
		s.TurnEnd(errText)
		return true
	})
}

func (d *Gemini) Interrupt(s Session) {
	s.Lock()
	session, p := s.Config().Thread, s.Proc()
	var asks []*geminiAsk
	for _, a := range s.DropAsks() {
		if g, ok := a.raw.(*geminiAsk); ok {
			asks = append(asks, g)
		}
	}
	s.Unlock()
	if p == nil {
		return
	}
	for _, g := range asks {
		_ = p.reply(g.id, map[string]any{"outcome": map[string]any{"outcome": "cancelled"}})
	}
	_ = p.notify("session/cancel", map[string]any{"sessionId": session})
}

func (d *Gemini) SetMode(s Session, mode string) {
	s.Lock()
	session, p := s.Config().Thread, s.Proc()
	s.Unlock()
	if p != nil && session != "" {
		go p.call("session/set_mode", map[string]any{"sessionId": session, "modeId": geminiMode(mode)}, 30*time.Second)
	}
}

func (d *Gemini) SetEffort(s Session, effort string) {}

func (d *Gemini) History(s Session) {}

func (d *Gemini) flush(s Session) {
	if d.msg.Len() > 0 {
		s.Say(d.msg.String())
		d.msg.Reset()
	}
}

func geminiTool(call map[string]any) (name, sum, station string) {
	kind, _ := call["kind"].(string)
	title, _ := call["title"].(string)
	path := ""
	if locs, _ := call["locations"].([]any); len(locs) > 0 {
		l, _ := locs[0].(map[string]any)
		path, _ = l["path"].(string)
	}
	target := OneLine(title)
	if path != "" {
		target = ShortPath(path)
	}
	switch kind {
	case "read":
		return "Read", target, "Read"
	case "search":
		return "Grep", OneLine(title), "Read"
	case "edit":
		return "Edit", target, "Code"
	case "delete":
		return "Delete", target, "Code"
	case "move":
		return "Move", target, "Code"
	case "execute":
		return "Bash", OneLine(title), commandStation(title)
	case "fetch":
		return "WebFetch", OneLine(title), "Read"
	case "think":
		return "Agent", OneLine(title), "Think"
	}
	return "Tool", OneLine(title), "Run"
}

func geminiContent(call map[string]any) string {
	var b strings.Builder
	items, _ := call["content"].([]any)
	for _, c := range items {
		cm, _ := c.(map[string]any)
		switch cm["type"] {
		case "content":
			inner, _ := cm["content"].(map[string]any)
			t, _ := inner["text"].(string)
			b.WriteString(t)
			b.WriteByte('\n')
		}
	}
	return b.String()
}

func (d *Gemini) handle(s Session, p *Proc, msg rpcMsg) {
	var params map[string]any
	readJSON("gemini "+msg.Method, msg.Params, &params)
	switch msg.Method {
	case "session/update":
		up, _ := params["update"].(map[string]any)
		s.Event(func() bool { return d.update(s, up) })
	case "session/request_permission":
		call, _ := params["toolCall"].(map[string]any)
		name, sum, _ := geminiTool(call)
		ask := &geminiAsk{id: msg.ID}
		opts, _ := params["options"].([]any)
		canAlways := false
		for _, o := range opts {
			om, _ := o.(map[string]any)
			ask.options = append(ask.options, om)
			if om["kind"] == "allow_always" {
				canAlways = true
			}
		}
		a := Ask{ReqID: string(msg.ID), Tool: name, Summary: sum, CanAlways: canAlways, raw: ask}
		if name == "Bash" {
			a.Input = map[string]any{"command": sum}
		}
		s.Event(func() bool { d.flush(s); s.Ask(a); return true })
	default:
		if len(msg.ID) > 0 {
			_ = p.replyError(msg.ID, "switchboard does not handle "+msg.Method)
		}
	}
}

func (d *Gemini) update(s Session, up map[string]any) bool {
	kind, _ := up["sessionUpdate"].(string)
	text := func() string {
		c, _ := up["content"].(map[string]any)
		t, _ := c["text"].(string)
		return t
	}
	switch kind {
	case "user_message_chunk":
		if d.loading {
			d.flush(s)
			if t, imgs, ok := geminiReplayUser(up["content"]); ok {
				if s.Dispatcher() {
					t = strings.TrimPrefix(t, s.Instructions(true)+"\n\n")
				}
				message := d.replayText(t)
				if message != "" || len(imgs) > 0 {
					s.AddUser(message, imgs)
				}
			}
		}
		return false
	case "agent_message_chunk":
		if meta, _ := up["_meta"].(map[string]any); meta != nil && meta["reset"] == true {
			d.msg.Reset()
		}
		d.msg.WriteString(text())
		if !s.Replaying() && s.Doing() != "Writing" {
			s.SetDoing("Writing")
			s.Live()
			return true
		}
		return false
	case "agent_thought_chunk":
		d.flush(s)
		if s.Doing() != "Thinking" {
			s.Think()
			return true
		}
		return false
	case "tool_call":
		d.flush(s)
		id, _ := up["toolCallId"].(string)
		name, sum, station := geminiTool(up)
		if _, _, ok := s.Tool(id); !ok {
			s.ToolStart(id, name, sum, station)
		}
		return d.finish(s, id, up) || true
	case "tool_call_update":
		id, _ := up["toolCallId"].(string)
		return d.finish(s, id, up)
	}
	return false
}

func (d *Gemini) finish(s Session, id string, up map[string]any) bool {
	status, _ := up["status"].(string)
	if status != "completed" && status != "failed" {
		return false
	}
	s.SetDiff(id, GeminiDiffs(up))
	return s.ToolEnd(id, geminiContent(up), status == "failed")
}

func (d *Gemini) Answer(s Session, a *Ask, allow, always bool, _ map[string]string, _ string) {
	ask, _ := a.raw.(*geminiAsk)
	p := proc(s)
	if ask == nil || p == nil {
		return
	}
	want := []string{"reject_once", "reject_always"}
	if allow {
		want = []string{"allow_once", "allow_always"}
		if always {
			want = []string{"allow_always", "allow_once"}
		}
	}
	for _, k := range want {
		for _, o := range ask.options {
			if o["kind"] == k {
				_ = p.reply(ask.id, map[string]any{"outcome": map[string]any{"outcome": "selected", "optionId": o["optionId"]}})
				return
			}
		}
	}
	_ = p.reply(ask.id, map[string]any{"outcome": map[string]any{"outcome": "cancelled"}})
}

func (d *Gemini) AdoptLines(s Session, lines []hostd.LogLine, read func([]byte), lostUpTo int) func([]byte) {
	prompts, load := map[string]bool{}, ""
	for _, l := range lines {
		var m struct {
			ID     json.RawMessage `json:"id"`
			Method string          `json:"method"`
		}
		if !l.In || json.Unmarshal(l.Data, &m) != nil {
			continue
		}
		switch m.Method {
		case "session/prompt":
			prompts[string(m.ID)] = true
		case "session/load":
			load = string(m.ID)
		}
	}
	if load != "" {
		s.Lock()
		d.loading = true
		s.Unlock()
	}
	return func(line []byte) {
		var m rpcMsg
		if json.Unmarshal(line, &m) == nil && m.Method == "" && len(m.ID) > 0 {
			id := string(m.ID)
			switch {
			case prompts[id] || lostPrompt(id, lostUpTo) && promptResult(m.Result):
				var err error
				if m.Error != nil {
					err = errors.New(m.Error.Message)
				}
				d.promptDone(s, m.Result, err)
				return
			case id == load:
				s.Event(func() bool {
					d.flush(s)
					d.loading = false
					return true
				})
				return
			}
		}
		read(line)
	}
}
