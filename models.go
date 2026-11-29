package main

import (
	"bufio"
	"encoding/json"
	"sync"
	"time"

	"switchboard/platform"
)

var staticModels = map[string][]string{
	"claude": {"fable", "opus", "sonnet", "haiku"},
	"gemini": {"auto", "gemini-3.1-pro-preview", "gemini-3-flash-preview", "gemini-2.5-pro"},
}

type codexModel struct {
	Model   string
	Efforts []string
	Default bool
}

var (
	codexModelsMu sync.Mutex
	codexModels   []codexModel
)

func (h *Hub) models(provider string) []string {
	if provider == "codex" {
		codexModelsMu.Lock()
		defer codexModelsMu.Unlock()
		var names []string
		for _, m := range codexModels {
			names = append(names, m.Model)
		}
		return names
	}
	if provider == "" || provider == "claude" {
		h.mu.Lock()
		defer h.mu.Unlock()
		if h.claudeModels != nil {
			return h.claudeModels
		}
		return staticModels["claude"]
	}
	return staticModels[provider]
}

func (h *Hub) loadClaudeModels() {
	if checkBin(h, "claude") != nil {
		return
	}
	info, err := h.claudeInitialize("")
	if err != nil {
		return
	}
	var names []string
	for _, m := range info.Models {
		// The picker adds its own Default entry.
		if m.Value != "" && m.Value != "default" {
			names = append(names, m.Value)
		}
	}
	if names == nil {
		return
	}
	h.mu.Lock()
	h.claudeModels = names
	h.mu.Unlock()
}

func (h *Hub) loadCodexModels() {
	if checkBin(h, "codex") != nil {
		return
	}
	cmd := platform.Command(h.bin("codex"), "app-server")
	in, err := cmd.StdinPipe()
	if err != nil {
		return
	}
	out, err := cmd.StdoutPipe()
	if err != nil {
		return
	}
	if h.start(cmd, false) != nil {
		return
	}
	defer func() {
		platform.KillTree(cmd.Process)
		_ = cmd.Wait()
		h.reaped(cmd.Process)
	}()
	for _, l := range []string{
		`{"id":1,"method":"initialize","params":{"clientInfo":{"name":"switchboard","version":"0.1"}}}`,
		`{"method":"initialized"}`,
		`{"id":2,"method":"model/list","params":{}}`,
	} {
		_, _ = in.Write([]byte(l + "\n"))
	}
	done := make(chan []codexModel, 1)
	go func() {
		sc := bufio.NewScanner(out)
		sc.Buffer(make([]byte, 0, 1<<20), 16<<20)
		for sc.Scan() {
			var m struct {
				ID     json.RawMessage `json:"id"`
				Result struct {
					Data []struct {
						Model   string `json:"model"`
						Default bool   `json:"isDefault"`
						Efforts []struct {
							Effort string `json:"reasoningEffort"`
						} `json:"supportedReasoningEfforts"`
					} `json:"data"`
				} `json:"result"`
			}
			if json.Unmarshal(sc.Bytes(), &m) != nil || string(m.ID) != "2" {
				continue
			}
			var models []codexModel
			for _, d := range m.Result.Data {
				cm := codexModel{Model: d.Model, Default: d.Default}
				for _, e := range d.Efforts {
					cm.Efforts = append(cm.Efforts, e.Effort)
				}
				models = append(models, cm)
			}
			done <- models
			return
		}
		done <- nil
	}()
	select {
	case models := <-done:
		codexModelsMu.Lock()
		codexModels = models
		codexModelsMu.Unlock()
	case <-time.After(20 * time.Second):
	}
}
