package main

import (
	"context"
	"errors"
	"io"
	"os"
	"runtime"
	"slices"
	"strings"
	"time"

	"switchboard/driver"
	"switchboard/host"
)

type dispCheck struct {
	on         string
	account    string
	preference string
	agents     []string
	goos       string
	fail       string
}

func fixDispatcherPlace(s *Settings) {
	if !slices.Contains(providers, s.DispatcherProvider) {
		s.DispatcherProvider = ""
	}
	if s.DispatcherHost != "" {
		if _, ok := s.host(s.DispatcherHost); !ok {
			s.DispatcherHost = ""
		}
	}
	if _, ok := s.account(s.DispatcherHost, s.DispatcherAccount); !ok {
		s.DispatcherAccount = ""
	}
}

func dispatcherHome(on string) string {
	if on != "" {
		return "~"
	}
	home, _ := os.UserHomeDir()
	return home
}

func (h *Hub) dispatcherHost() string {
	d := h.Dispatcher
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.Meta.Host
}

func (h *Hub) restoreDispatcher() {
	d := h.Dispatcher
	m := d.Meta
	if m.HostProc != "" {
		h.queueCleanup(pendingCleanup{Meta: m, Proc: m.HostProc})
		d.Meta.HostProc = ""
	}
	switch {
	case !m.Launched:
	case m.Host == "" && m.Provider == "codex" && m.Thread != "":
		preview := &codexPreview{id: m.ID, thread: m.Thread, account: m.Account, home: codexHome(h, m)}
		d.codexPreview = preview
		h.loading.Go(func() {
			f, err := openCodexRollout(preview.home, preview.thread)
			if err != nil {
				return
			}
			defer f.Close()
			d.loadCodexPreview(preview, m, f)
		})
	case m.Host == "":
		_, d.historyDue = d.drv.(driver.Claude)
	default:
		h.queueOnHost(m.Host, func() { h.lateHistory(d) })
	}
}

type codexPreview struct {
	id, thread, account, home string
	prefixLen                 int
}

func (p *codexPreview) matches(d *Agent) bool {
	m := d.Meta
	return d.Dispatcher() && m.Launched && m.Host == "" && m.Provider == "codex" &&
		m.ID == p.id && m.Thread == p.thread && m.Account == p.account && codexHome(d.hub, m) == p.home
}

func (d *Agent) loadCodexPreview(p *codexPreview, m Meta, r io.Reader) {
	preview := newAgent(nil, m)
	preview.drv.(*driver.Codex).ReplayRollout(preview, r)
	if len(preview.Entries) == 0 {
		return
	}
	d.Event(func() bool {
		if d.codexPreview != p || !p.matches(d) || len(d.Entries) != 0 || d.busy() || d.p != nil {
			return false
		}
		d.Entries = preview.Entries
		p.prefixLen = len(d.Entries)
		return true
	})
}

func (d *Agent) useDispatcherProvider(p string) bool {
	if p == "" || providerOf(d.Meta) == p {
		return false
	}
	d.Meta.Provider = p
	if p == "claude" {
		d.Meta.Provider = ""
	}
	d.Meta.Model, d.Meta.Effort = "", ""
	d.drv = driverFor(p)
	d.historyDue = false
	return true
}

func (h *Hub) placeDispatcher() {
	if h.demo {
		return
	}
	h.mu.Lock()
	set, check := h.settings, h.disp
	h.mu.Unlock()
	on, account := set.DispatcherHost, set.DispatcherAccount
	d := h.Dispatcher
	d.mu.Lock()
	pref := set.DispatcherProvider
	if d.Meta.Host == on && d.Meta.Account == account && d.appliedDispatcherPreference == pref {
		d.mu.Unlock()
		return
	}
	if d.busy() || len(d.Pending) > 0 {
		d.mu.Unlock()
		return
	}
	d.appliedDispatcherPreference = pref
	p := pref
	if p == "" {
		if on == "" {
			p = firstInstalled(h.installedHere)
		} else if check.on == on && check.account == account && len(check.agents) > 0 {
			p = check.agents[0]
		}
	}
	switched := d.useDispatcherProvider(p)
	moved := d.Meta.Host != on
	reset := switched || moved || d.Meta.Account != account
	if !reset && (p != "" || d.p == nil) {
		d.mu.Unlock()
		go h.checkDispatcher()
		return
	}
	old := d.p
	d.p = nil
	if old != nil {
		d.costBase += d.procCost
		d.procCost = 0
	}
	var away pendingCleanup
	if ref := d.Meta.HostProc; ref != "" && d.Meta.Host != "" && hostState(d.Meta.Host) != host.Connected {
		away = pendingCleanup{Meta: d.Meta, Proc: ref}
	}
	if reset {
		d.Meta.ID, d.Meta.Thread, d.Meta.Launched = driver.NewID(), "", false
		d.Meta.Cwd = dispatcherHome(on)
	}
	d.Meta.Host, d.Meta.Account, d.Meta.HostProc = on, account, ""
	if d.State == Failed {
		d.State, d.Err = Done, ""
	}
	if switched {
		d.addEntry(Entry{Kind: EntryNote, Text: "The dispatcher starts a new conversation with " + providerName(p) + " on " + hostLabel(on) + "."})
	} else if moved {
		d.addEntry(Entry{Kind: EntryNote, Text: "The dispatcher now runs on " + hostLabel(on) + " and starts a new conversation there."})
	}
	d.mu.Unlock()
	if away.Proc != "" {
		h.queueCleanup(away)
	}
	if old != nil {
		old.Stop()
	}
	d.changed()
	go h.save()
	go h.checkDispatcher()
}

func foundAgents(find func(string) (string, error)) ([]string, error) {
	var out []string
	var why error
	for _, p := range providers {
		path, err := find(p)
		if err != nil && why == nil {
			why = err
		}
		if path != "" {
			out = append(out, p)
		}
	}
	if len(out) > 0 {
		return out, nil
	}
	return nil, why
}

func dispatcherAgentsOn(h *Hub, on, account string) ([]string, error) {
	return foundAgents(func(p string) (string, error) { return agentOn(h, on, account, p) })
}

func hostOS(on string) string {
	if on == "" {
		return runtime.GOOS
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	info, _ := hosts.get(on).Info(ctx)
	return info.OS
}

func (h *Hub) checkDispatcher() {
	d := h.Dispatcher
	d.mu.Lock()
	on, account, pref := d.Meta.Host, d.Meta.Account, d.appliedDispatcherPreference
	d.mu.Unlock()
	next := dispCheck{on: on, account: account, preference: pref}
	if on != "" && hostState(on) == host.Connected {
		agents, err := dispatcherAgentsOn(h, on, account)
		next.agents, next.goos = agents, hostOS(on)
		if err != nil {
			next.fail = err.Error()
		}
		if (pref == "" || pref == "claude") && slices.Contains(agents, "claude") {
			if err := claudeSignedIn(h, Meta{Host: on, Account: account}); err != nil {
				next.fail = err.Error()
			}
		}
	}
	h.mu.Lock()
	same := h.disp.on == next.on && h.disp.account == account && h.disp.preference == pref && h.disp.goos == next.goos && h.disp.fail == next.fail && slices.Equal(h.disp.agents, next.agents)
	h.disp = next
	h.mu.Unlock()
	if !same {
		d.changed()
		h.each(func(v *View) { v.s.Update(v.fillEmptyAgents) })
	}
}

func (h *Hub) dispatcherAgents() (on string, agents []string, goos string, known bool, fail string) {
	d := h.Dispatcher
	d.mu.Lock()
	on, account, pref := d.Meta.Host, d.Meta.Account, d.appliedDispatcherPreference
	d.mu.Unlock()
	if on == "" {
		return "", h.agentsHere(), runtime.GOOS, true, ""
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.disp.on != on || h.disp.account != account || h.disp.preference != pref || h.disp.goos == "" {
		return on, nil, "", false, ""
	}
	return on, h.disp.agents, h.disp.goos, true, h.disp.fail
}

func (h *Hub) dispatcherWarning() string {
	on, agents, goos, known, fail := h.dispatcherAgents()
	if p := h.Settings().DispatcherProvider; p != "" && known && fail == "" && !slices.Contains(agents, p) {
		return providerName(p) + " is not installed on " + hostLabel(on) + ". Install it with `" + installCommand(p, goos) + "` or choose another dispatcher in Settings > Agents."
	}
	return dispatcherWarning(on, hostState(on) == host.Connected, known, agents, goos, fail)
}

func dispatcherWarning(on string, connected, known bool, agents []string, goos, fail string) string {
	switch {
	case fail != "":
		return fail
	case len(agents) > 0:
		return ""
	case on == "":
		return noAgentText()
	case !connected:
		return "The dispatcher runs on " + on + ", which is unreachable. Messages to it wait until it is back."
	case !known:
		return ""
	}
	return noAgentOnText(on, goos)
}

func installList(goos string) string {
	var cmds []string
	for _, p := range providers {
		cmds = append(cmds, providerName(p)+" with `"+installCommand(p, goos)+"`")
	}
	return strings.Join(cmds[:len(cmds)-1], ", ") + " or " + cmds[len(cmds)-1]
}

func noAgentText() string {
	return "No coding agent is installed, so the dispatcher cannot run. Install one in a terminal, then send again: " +
		installList(runtime.GOOS) + ". Or pick a host for the dispatcher in Settings > Hosts."
}

func noAgentOnText(on, goos string) string {
	return "No coding agent is installed on " + on + ", so the dispatcher cannot run. Install one there, then send again: " +
		installList(goos) + "."
}

func (h *Hub) pickDispatcher() error {
	if h.demo {
		return nil
	}
	d := h.Dispatcher
	d.mu.Lock()
	on, account, cwd, pref := d.Meta.Host, d.Meta.Account, d.Meta.Cwd, d.appliedDispatcherPreference
	d.mu.Unlock()
	if err := h.hostReady(on); err != nil {
		return err
	}
	p := pref
	if p != "" {
		if err := checkBinOn(h, on, account, p); err != nil {
			return err
		}
	} else if on == "" {
		if p = firstInstalled(h.installedHere); p == "" {
			return errors.New(noAgentText())
		}
	} else {
		agents, err := dispatcherAgentsOn(h, on, account)
		if err != nil {
			return err
		}
		if len(agents) == 0 {
			return errors.New(noAgentOnText(on, hostOS(on)))
		}
		p = agents[0]
	}
	if on != "" && strings.HasPrefix(cwd, "~") {
		cwd = remoteHome(on, cwd)
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.Meta.Host != on || d.Meta.Account != account || d.appliedDispatcherPreference != pref {
		return nil
	}
	d.Meta.Cwd = cwd
	if d.p == nil && d.useDispatcherProvider(p) {
		d.Meta.ID, d.Meta.Thread, d.Meta.Launched = driver.NewID(), "", false
	}
	return nil
}
