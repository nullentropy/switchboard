package driver

import (
	"encoding/json"
	"strconv"
	"strings"

	"switchboard/attach"
	"switchboard/hostd"
)

func Lines(d Driver, s Session, p *Proc) func([]byte) {
	switch d := d.(type) {
	case *Codex:
		return func(line []byte) {
			if msg, ok := p.route(line); ok {
				d.handle(s, p, msg)
			}
		}
	case *Gemini:
		p.rpcTag = true
		return func(line []byte) {
			if msg, ok := p.route(line); ok {
				d.handle(s, p, msg)
			}
		}
	case Claude:
		return func(line []byte) { claudeLine(s, p, line) }
	}
	return nil
}

func Sent(d Driver, line []byte) (string, []attach.Image, bool) {
	var m map[string]any
	if json.Unmarshal(line, &m) != nil {
		return "", nil, false
	}
	texts := func(parts []any) string {
		var out []string
		for _, x := range parts {
			if p, _ := x.(map[string]any); p != nil && p["type"] == "text" {
				if t, _ := p["text"].(string); t != "" {
					out = append(out, t)
				}
			}
		}
		return strings.Join(out, "\n\n")
	}
	params, _ := m["params"].(map[string]any)
	switch d.(type) {
	case Claude:
		if m["type"] != "user" {
			return "", nil, false
		}
		msg, _ := m["message"].(map[string]any)
		if t, ok := msg["content"].(string); ok && t != "" {
			return t, nil, true
		}
		return claudeReplayUser(msg["content"])
	case *Codex:
		if m["method"] != "turn/start" {
			return "", nil, false
		}
		input, _ := params["input"].([]any)
		if t := texts(input); t != "" {
			return t, nil, true
		}
	case *Gemini:
		if m["method"] != "session/prompt" {
			return "", nil, false
		}
		prompt, _ := params["prompt"].([]any)
		if t := strings.TrimSpace(texts(prompt)); t != "" {
			return t, nil, true
		}
	}
	return "", nil, false
}

func OpenTurn(d Driver, lines []hostd.LogLine) bool {
	open, known := false, true
	set := func(v bool) { open, known = v, true }
	prompts := map[string]bool{}
	var prev uint64
	for _, l := range lines {
		if l.Seq > prev+1 {
			known = false
		}
		prev = l.Seq
		var m struct {
			Type   string          `json:"type"`
			ID     json.RawMessage `json:"id"`
			Method string          `json:"method"`
			Result json.RawMessage `json:"result"`
		}
		if json.Unmarshal(l.Data, &m) != nil {
			continue
		}
		switch d.(type) {
		case Claude:
			switch {
			case l.In && m.Type == "user":
				set(true)
			case !l.In && m.Type == "result":
				set(false)
			}
		case *Codex:
			switch {
			case !l.In && m.Method == "turn/started":
				set(true)
			case !l.In && m.Method == "turn/completed":
				set(false)
			}
		case *Gemini:
			switch {
			case l.In && m.Method == "session/prompt":
				prompts[string(m.ID)] = true
				set(true)
			case !l.In && m.Method == "" && (prompts[string(m.ID)] || promptResult(m.Result)):
				set(false)
			}
		}
	}
	return open || !known
}

func lostPrompt(id string, upTo int) bool {
	n, err := strconv.Atoi(id)
	return err == nil && n <= upTo
}

func promptResult(raw json.RawMessage) bool {
	var r struct {
		StopReason string `json:"stopReason"`
	}
	return json.Unmarshal(raw, &r) == nil && r.StopReason != ""
}
