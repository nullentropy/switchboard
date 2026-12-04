package main

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"time"
)

var providers = []string{"claude", "codex", "gemini"}

func providerName(p string) string {
	switch p {
	case "codex":
		return "Codex"
	case "gemini":
		return "Gemini"
	}
	return "Claude"
}

func providerOf(m Meta) string {
	if m.Provider == "" {
		return "claude"
	}
	return m.Provider
}

func driverFor(p string) driver {
	switch p {
	case "codex":
		return &codexDriver{}
	case "gemini":
		return &geminiDriver{}
	}
	return claudeDriver{}
}

func (h *Hub) bin(provider string) string {
	if provider == "" {
		provider = "claude"
	}
	if b := h.bins[provider]; b != "" {
		return b
	}
	b, err := exec.LookPath(provider)
	if err == nil {
		return b
	}
	if provider == "claude" {
		if home, err := os.UserHomeDir(); err == nil {
			if b, err := exec.LookPath(filepath.Join(home, ".local", "bin", "claude")); err == nil {
				return b
			}
		}
	}
	return provider
}

func installCommand(provider, goos string) string {
	switch provider {
	case "codex":
		switch goos {
		case "darwin":
			return "brew install --cask codex"
		case "windows":
			return `powershell -ExecutionPolicy ByPass -c "irm https://chatgpt.com/codex/install.ps1 | iex"`
		}
		return "curl -fsSL https://chatgpt.com/codex/install.sh | CODEX_NON_INTERACTIVE=1 sh"
	case "gemini":
		if goos == "darwin" {
			return "brew install gemini-cli"
		}
		return "npm install -g @google/gemini-cli"
	}
	if goos == "windows" {
		return "irm https://claude.ai/install.ps1 | iex"
	}
	return "curl -fsSL https://claude.ai/install.sh | bash"
}

func checkBin(h *Hub, provider string) error {
	if provider == "" {
		provider = "claude"
	}
	b := h.bin(provider)
	if _, err := exec.LookPath(b); err != nil {
		return fmt.Errorf("%s is not installed: %s is not on PATH. Install it with `%s` in a terminal, then send again", providerName(provider), provider, installCommand(provider, runtime.GOOS))
	}
	return nil
}

func firstInstalled(installed func(string) bool) string {
	for _, p := range providers {
		if installed(p) {
			return p
		}
	}
	return ""
}

func (h *Hub) installedHere(p string) bool { return checkBin(h, p) == nil }

func (h *Hub) agentsHere() []string {
	var out []string
	for _, p := range providers {
		if h.installedHere(p) {
			out = append(out, p)
		}
	}
	return out
}

func noAgentText() string {
	var cmds []string
	for _, p := range providers {
		cmds = append(cmds, providerName(p)+" with `"+installCommand(p, runtime.GOOS)+"`")
	}
	return "No coding agent is installed, so the dispatcher cannot run. Install one in a terminal, then send again: " +
		strings.Join(cmds[:len(cmds)-1], ", ") + " or " + cmds[len(cmds)-1] + "."
}

func (h *Hub) pickDispatcher() error {
	if h.demo {
		return nil
	}
	p := firstInstalled(h.installedHere)
	if p == "" {
		return errors.New(noAgentText())
	}
	d := h.Dispatcher
	d.mu.Lock()
	if providerOf(d.Meta) != p && d.p == nil {
		d.Meta.Provider = p
		if p == "claude" {
			d.Meta.Provider = ""
		}
		d.Meta.ID, d.Meta.Thread, d.Meta.Launched = newID(), "", false
		d.Meta.Model, d.Meta.Effort = "", ""
		d.drv = driverFor(p)
	}
	d.mu.Unlock()
	return nil
}

func (h *Hub) watchAgents() {
	last := strings.Join(h.agentsHere(), ",")
	for range time.Tick(5 * time.Second) {
		now := strings.Join(h.agentsHere(), ",")
		if now == last {
			continue
		}
		last = now
		_ = h.pickDispatcher()
		go h.loadClaudeModels()
		go h.loadCodexModels()
		h.Dispatcher.changed()
		h.each(func(v *View) { v.s.Update(v.fillEmptyAgents) })
	}
}
