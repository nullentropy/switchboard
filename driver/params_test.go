package driver

import (
	"strings"
	"testing"
)

func TestCodexGeminiGetToolServer(t *testing.T) {
	url := "http://127.0.0.1:42/mcp/towel"
	params := codexStartParams(nil, Config{Cwd: "/heart-of-gold", Mode: "default", Effort: "high"}, url)
	cfg, _ := params["config"].(map[string]any)
	servers, _ := cfg["mcp_servers"].(map[string]any)
	sb, _ := servers["switchboard"].(map[string]any)
	if sb["url"] != url || cfg["model_reasoning_effort"] != "high" {
		t.Fatalf("codex config: %+v", cfg)
	}
	if _, ok := codexStartParams(nil, Config{Cwd: "/heart-of-gold"}, "")["config"]; ok {
		t.Fatal("codex got a config with no server to point at")
	}
	if got := geminiServers(url, true); len(got) != 1 || got[0].(map[string]any)["url"] != url || got[0].(map[string]any)["type"] != "http" {
		t.Fatalf("gemini servers: %+v", got)
	}
	if got := geminiServers(url, false); len(got) != 0 {
		t.Fatalf("a gemini without http MCP would refuse the session: %+v", got)
	}
}

func TestReadOnlyCannotWrite(t *testing.T) {
	m := Config{ID: "talk", Cwd: "/heart-of-gold", Mode: "plan", ReadOnly: true}
	if params := codexStartParams(nil, m, ""); params["approvalPolicy"] != "never" || params["sandbox"] != "read-only" || params["approvalsReviewer"] != "user" {
		t.Fatalf("codex params: %+v", params)
	}
	if approval, sandbox := codexPolicyFor(nil, m); approval != "never" || sandbox["type"] != "readOnly" {
		t.Fatalf("codex turn policy: %s %+v", approval, sandbox)
	}
	args := strings.Join(claudeArgs(m, []string{"--mcp-config", "{}"}), " ")
	for _, want := range []string{"--permission-mode plan", "--strict-mcp-config", "--disallowedTools Bash,Edit,MultiEdit,Write,NotebookEdit,ExitPlanMode"} {
		if !strings.Contains(args, want) {
			t.Errorf("claude args lack %q: %s", want, args)
		}
	}
	if args := strings.Join(claudeArgs(Config{ID: "zaphod", Mode: "acceptEdits"}, nil), " "); strings.Contains(args, "--strict-mcp-config") || strings.Contains(args, "disallowedTools") {
		t.Errorf("an ordinary session is restricted: %s", args)
	}
}
