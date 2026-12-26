package driver

import (
	"bufio"
	"encoding/json"
	"io"
	"path/filepath"
	"strings"
)

func CodexRollout(home, thread string) string {
	if thread == "" || strings.ContainsAny(thread, `*?[\/`) {
		return ""
	}
	found, _ := filepath.Glob(filepath.Join(home, "sessions", "*", "*", "*", "rollout-*-"+thread+".jsonl"))
	if len(found) == 0 {
		return ""
	}
	return found[len(found)-1]
}

func (d *Codex) ReplayRollout(s Session, r io.Reader) {
	sc := bufio.NewScanner(r)
	sc.Buffer(make([]byte, 0, 64<<10), 64<<20)
	s.SetReplaying(true)
	for sc.Scan() {
		var line struct {
			Type    string `json:"type"`
			Payload struct {
				Type string         `json:"type"`
				Item map[string]any `json:"item"`
			} `json:"payload"`
		}
		if json.Unmarshal(sc.Bytes(), &line) != nil || line.Type != "event_msg" || line.Payload.Type != "item_completed" {
			continue
		}
		if it := rolloutItem(line.Payload.Item); it != nil {
			d.item(s, it, true)
		}
	}
	s.SetReplaying(false)
	s.ForgetTools()
}

func rolloutItem(in map[string]any) map[string]any {
	str := func(k string) string { s, _ := in[k].(string); return s }
	out := map[string]any{"id": str("id")}
	switch str("type") {
	case "UserMessage":
		out["type"], out["content"] = "userMessage", in["content"]
	case "AgentMessage":
		var b strings.Builder
		switch c := in["content"].(type) {
		case string:
			b.WriteString(c)
		case []any:
			for _, p := range c {
				pm, _ := p.(map[string]any)
				t, _ := pm["text"].(string)
				b.WriteString(t)
			}
		}
		out["type"], out["text"] = "agentMessage", b.String()
	case "CommandExecution":
		cmd := str("command")
		if parts, ok := in["command"].([]any); ok {
			var ss []string
			for _, p := range parts {
				ps, _ := p.(string)
				ss = append(ss, ps)
			}
			cmd = strings.Join(ss, " ")
			if len(ss) == 3 && (ss[1] == "-lc" || ss[1] == "-c") {
				cmd = ss[2]
			}
		}
		var acts []any
		if parsed, _ := in["parsed_cmd"].([]any); len(parsed) == 1 {
			p, _ := parsed[0].(map[string]any)
			act := map[string]any{"type": p["type"], "path": p["path"], "query": p["query"]}
			if p["type"] == "list_files" {
				act["type"] = "listFiles"
			}
			acts = append(acts, act)
		}
		out["type"], out["command"], out["commandActions"] = "commandExecution", cmd, acts
		out["status"], out["aggregatedOutput"] = in["status"], in["aggregated_output"]
	case "McpToolCall":
		out["type"], out["server"], out["tool"] = "mcpToolCall", in["server"], in["tool"]
		out["status"], out["error"] = in["status"], in["error"]
	case "WebSearch":
		out["type"], out["query"] = "webSearch", in["query"]
	default:
		return nil
	}
	return out
}
