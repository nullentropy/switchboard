package main

import (
	"context"
	"fmt"
	"strconv"
	"strings"
	"time"

	caution "github.com/nullentropy/caution"

	"switchboard/host"
	"switchboard/hostd"
)

type probeRow struct {
	What, Found, Fix string
	OK               bool
	Install          string
}

var agentSignIn = map[string]struct{ check, login string }{
	"claude": {"claude auth status", "claude auth login"},
	"codex":  {"codex login status", "codex login --device-auth"},
}

func (h *Hub) probeHost(on string) []probeRow {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	hh := hosts.get(on)
	c, _ := h.Settings().host(on)
	var rows []probeRow
	if err := h.hostReady(on); err != nil {
		fix := terminal(on, "")
		switch c.Kind {
		case "docker":
			fix = host.Line([]string{"docker", "start", c.Container})
		case "devcontainer":
			fix = host.Line([]string{"devcontainer", "up", "--workspace-folder", c.Folder})
		}
		return []probeRow{{What: "Reachable", Found: err.Error(), Fix: fix}}
	}
	rows = append(rows, probeRow{What: "Reachable", Found: "yes", OK: true})
	info, _ := hh.Info(ctx)
	sys := fmt.Sprintf("%s/%s, %d cores", info.OS, info.Arch, info.Cores)
	if l, err := hh.Load(ctx); err == nil {
		sys += ", " + l.String()
	}
	rows = append(rows, probeRow{What: "Machine", Found: sys, OK: true},
		probeRow{What: "Suggested cap", Found: strconv.Itoa(max(2, info.Cores/2)) + " sessions, from its cores", OK: true})
	run := func(script string, env []string) (string, bool) {
		r, err := hh.Run(ctx, host.Cmd{Argv: []string{"sh", "-c", script}, Env: env, Timeout: time.Minute})
		if err != nil {
			return err.Error(), false
		}
		return strings.TrimSpace(string(r.Out) + string(r.Err)), r.Code == 0
	}
	if out, ok := run("git --version", nil); ok {
		row := probeRow{What: "git", Found: out, OK: true}
		if !gitAtLeast(out, 2, 40) {
			row.OK = false
			row.Found += "; merge conflict flags and upstream aware diffs need git 2.40"
			row.Fix = "upgrade git on the host"
		}
		rows = append(rows, row)
	} else {
		rows = append(rows, probeRow{What: "git", Found: "not installed", Fix: "install git on the host"})
	}
	accounts := append([]Account{{}}, c.Accounts...)
	for _, acct := range accounts {
		env := h.Settings().accountEnv(on, acct.Name)
		suffix := ""
		if acct.Name != "" {
			suffix = " (" + acct.Name + ")"
		}
		for _, p := range providers {
			if acct.Name != "" && !accountTouches(acct, p) {
				continue
			}
			path, _ := whichOn(on, env, p)
			if path == "" {
				if acct.Name == "" {
					rows = append(rows, probeRow{What: providerName(p), Found: "not installed", Fix: installCommand(p, info.OS), Install: installCommand(p, info.OS)})
				}
				continue
			}
			ver, _ := run(p+" --version 2>&1 | head -1", env)
			row := probeRow{What: providerName(p) + suffix, Found: path + ", " + ver, OK: true}
			if s, ok := agentSignIn[p]; ok {
				if out, signed := run(s.check+" 2>&1", env); !signed {
					row.OK = false
					row.Found += "; not signed in"
					if line := firstLineOf(out); line != "" && !strings.HasPrefix(line, "{") {
						row.Found += ": " + line
					}
					row.Fix = terminal(on, envPrefix(env)+s.login)
				}
			}
			if _, checked := agentSignIn[p]; !checked {
				row.Found += "; its sign in is checked when a session starts"
			}
			rows = append(rows, row)
		}
	}
	if _, helper := hh.(*hostd.Host); helper {
		rows = append(rows, probeRow{What: "Helper", Found: "running", OK: true})
		if info.OS == "linux" {
			out, _ := run(logoutScript, nil)
			if row, bad := logoutRow(out); bad {
				rows = append(rows, row)
			}
		}
	} else {
		rows = append(rows, probeRow{What: "Helper", Found: "plain ssh; a dropped connection ends sessions", OK: true})
	}
	if out, ok := run(`ps -A -o args= | grep -E '^(claude|codex|gemini)( |$)|/(claude|codex|gemini)( |$)' | grep -v grep | wc -l`, nil); ok {
		n, _ := strconv.Atoi(strings.TrimSpace(out))
		if mine := h.sessionsOn(on); n > mine {
			rows = append(rows, probeRow{What: "Leftover agents", Found: fmt.Sprintf("%d agent processes run there, %d of them Switchboard's", n, mine), Fix: "check them with ps on the host"})
		}
	}
	if c.Kind == "docker" || c.Kind == "devcontainer" {
		rows = append(rows, h.volumeRows(ctx, hh, info)...)
	}
	for _, a := range h.Agents() {
		if m := a.Snapshot().Meta; m.Host == on {
			if u := h.unfetched(m); u != "" {
				rows = append(rows, probeRow{What: "Work only on " + on, Found: m.Title + ": " + u, Fix: "Fetch its branch to " + here + ", in Commands"})
			}
		}
	}
	return rows
}

func (h *Hub) sessionsOn(on string) int {
	n := 0
	for _, a := range h.Agents() {
		if a.Snapshot().Meta.Host == on && a.pid() != 0 {
			n++
		}
	}
	return n
}

func (h *Hub) volumeRows(ctx context.Context, hh host.Host, info host.Info) []probeRow {
	out, err := host.Output(ctx, hh, host.Cmd{Argv: []string{"sh", "-c", `cat /proc/self/mountinfo | awk '{print $5}'`}})
	if err != nil {
		return nil
	}
	mounts := strings.Fields(string(out))
	onVolume := func(p string) bool {
		for _, m := range mounts {
			if m != "/" && (p == m || strings.HasPrefix(p, strings.TrimSuffix(m, "/")+"/")) {
				return true
			}
		}
		return false
	}
	var rows []probeRow
	for _, d := range []struct{ what, path string }{{"Claude login and transcripts", claudeConfigDir(h, Meta{Host: hh.Name()})}, {"Worktrees and the helper", info.Data + "/switchboard"}} {
		if onVolume(d.path) {
			rows = append(rows, probeRow{What: d.what, Found: d.path + " is on a volume", OK: true})
		} else {
			rows = append(rows, probeRow{What: d.what, Found: d.path + " is not on a volume and is lost with the container", Fix: "mount a named volume there"})
		}
	}
	return rows
}

func gitAtLeast(version string, major, minor int) bool {
	f := strings.Fields(version)
	if len(f) < 3 {
		return false
	}
	parts := strings.Split(f[2], ".")
	if len(parts) < 2 {
		return false
	}
	ma, _ := strconv.Atoi(parts[0])
	mi, _ := strconv.Atoi(parts[1])
	return ma > major || ma == major && mi >= minor
}

func firstLineOf(s string) string {
	s = strings.TrimSpace(s)
	if i := strings.IndexByte(s, '\n'); i >= 0 {
		return s[:i]
	}
	return s
}

func envPrefix(env []string) string {
	var b strings.Builder
	for _, kv := range env {
		if k, v, ok := strings.Cut(kv, "="); ok && k != "PATH" {
			b.WriteString(k + "=" + host.Quote(v) + " ")
		}
	}
	return b.String()
}

func (v *View) testHost(on string) {
	box := caution.VStack().Gap(8).Align("stretch").Anchor(caution.A{Left: px(20), Right: px(20), Top: px(16), Bottom: px(64)})
	box.Add(caution.Label("Testing " + on + "…").FontSize(13).Color("$inkDim"))
	v.showDialog(caution.Dialog("Test "+on).CardSize(620, 520).Kids(
		caution.Scroll().Anchor(caution.A{Left: px(0), Right: px(0), Top: px(0), Bottom: px(56)}).Kids(box),
		caution.HStack().Gap(8).Anchor(caution.A{Right: px(20), Bottom: px(20)}).Kids(
			caution.Button("Back").OnClick(v.openSettings)),
	))
	go func() {
		rows := v.hub.probeHost(on)
		v.s.Update(func() {
			box.Clear()
			for _, r := range rows {
				mark, color := "✓", "$stReady"
				if !r.OK {
					mark, color = "✗", "$stFail"
				}
				line := caution.VStack().Gap(2).Align("stretch").Kids(
					caution.HStack().Gap(8).Kids(caution.Label(mark).FontSize(13).Color(color), caution.Label(r.What).FontSize(13).Weight(600).Color("$ink")),
					caution.Label(r.Found).FontSize(12).Color("$inkDim").Wrap())
				if r.Fix != "" {
					line.Add(caution.Label("Fix: " + r.Fix).FontSize(12).Mono().Color("$inkFaint").Wrap())
				}
				if r.Install != "" {
					cmd := r.Install
					line.Add(caution.HStack().Kids(caution.Button("Run on " + on + "…").OnClick(func() { v.confirmInstall(on, cmd) })))
				}
				box.Add(line)
			}
		})
	}()
}

func (v *View) confirmInstall(on, cmd string) {
	v.showDialog(caution.Dialog("Run on "+on+"?").CardSize(520, 220).Kids(
		caution.VStack().Gap(8).Align("stretch").Anchor(caution.A{Left: px(20), Right: px(20), Top: px(16)}).Kids(
			caution.Label("Switchboard runs this in "+on+"'s login shell, as your user there:").FontSize(13).Color("$inkDim").Wrap(),
			caution.Label(cmd).FontSize(12).Mono().Color("$ink").Wrap()),
		caution.HStack().Gap(8).Anchor(caution.A{Right: px(20), Bottom: px(20)}).Kids(
			caution.Button("Cancel").OnClick(func() { v.testHost(on) }),
			caution.Button("Run").Primary().OnClick(func() {
				v.runNotice("Installing on "+on, func() (string, error) { return v.hub.runInstall(on, cmd) })
			})),
	))
}

func (h *Hub) runInstall(on, cmd string) (string, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Minute)
	defer cancel()
	r, err := hosts.get(on).Run(ctx, host.Cmd{Argv: []string{"sh", "-c", cmd}, Timeout: 15 * time.Minute})
	if err != nil {
		return "", err
	}
	out := strings.TrimSpace(host.Redact(string(r.Out) + string(r.Err)))
	if lines := strings.Split(out, "\n"); len(lines) > 12 {
		out = strings.Join(lines[len(lines)-12:], "\n")
	}
	binCache.Lock()
	binCache.m = map[string]binCheck{}
	binCache.Unlock()
	if r.Code != 0 {
		return "", fmt.Errorf("the install exited with status %d:\n%s", r.Code, out)
	}
	return "Installed. Test the host again to check it.\n" + out, nil
}

var accountConfigVars = map[string]string{"claude": "CLAUDE_CONFIG_DIR", "codex": "CODEX_HOME", "gemini": "GEMINI_CLI_HOME"}

func accountTouches(a Account, provider string) bool {
	any := false
	for _, v := range accountConfigVars {
		if _, ok := a.Env[v]; ok {
			any = true
		}
	}
	_, mine := a.Env[accountConfigVars[provider]]
	return mine || !any
}

const logoutScript = `k=$(busctl get-property org.freedesktop.login1 /org/freedesktop/login1 org.freedesktop.login1.Manager KillUserProcesses 2>/dev/null)
l=$(loginctl show-user "$(id -un)" -p Linger --value 2>/dev/null)
printf '%s|%s' "$k" "$l"`

func logoutRow(out string) (probeRow, bool) {
	kill, linger, _ := strings.Cut(strings.TrimSpace(out), "|")
	if !strings.Contains(kill, "true") || strings.TrimSpace(linger) == "yes" {
		return probeRow{}, false
	}
	return probeRow{What: "Survives logout", Found: "logind ends your processes at logout and you do not linger, so sessions end when the connection closes", Fix: "loginctl enable-linger"}, true
}
