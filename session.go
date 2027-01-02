package main

import (
	"fmt"
	"io"
	"iter"
	"maps"
	"slices"
	"strings"

	"switchboard/attach"
	"switchboard/driver"
	"switchboard/host"
)

func (a *Agent) Lock()   { a.mu.Lock() }
func (a *Agent) Unlock() { a.mu.Unlock() }

func (a *Agent) Config() driver.Config {
	m := a.Meta
	return driver.Config{ID: m.ID, Host: m.Host, Account: m.Account, Cwd: m.Cwd, Title: m.Title,
		Mode: m.Mode, Model: m.Model, Effort: m.Effort, Thread: m.Thread, Launched: m.Launched, ReadOnly: m.readOnly()}
}

func (a *Agent) Proc() *driver.Proc { return a.p }

func (a *Agent) proc() *driver.Proc {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.p
}

func (a *Agent) SetThread(id string) { a.Meta.Thread = id }

func (a *Agent) SetHostProc(ref string) { a.Meta.HostProc = ref }

func (a *Agent) Dispatcher() bool { return a.hub != nil && a == a.hub.Dispatcher }

func (a *Agent) Replaying() bool { return a.replaying }

func (a *Agent) SetReplaying(on bool) { a.replaying = on }

func (a *Agent) LiveReplay() bool { return a.liveReplay }

func (a *Agent) StashCodex(hasTurns bool) func() {
	p := a.codexPreview
	a.codexPreview = nil
	if !hasTurns {
		return nil
	}
	if p == nil {
		if len(a.Entries) > 1 {
			return nil
		}
		return a.Stash()
	}
	if !p.matches(a) || p.prefixLen > len(a.Entries) {
		return nil
	}
	cur := a.Entries
	a.Entries = nil
	return func() {
		if len(a.Entries) == 0 {
			a.Entries = cur
		} else {
			a.appendAfterHistory(cur[p.prefixLen:])
			a.cleared++
		}
		a.ForgetTools()
	}
}

func (a *Agent) Stash() func() {
	cur := a.Entries
	a.Entries = nil
	a.cleared++
	return func() {
		if len(cur) <= 1 {
			a.appendAfterHistory(cur)
		} else {
			a.Entries = cur
			a.cleared++
		}
		a.ForgetTools()
	}
}

func (a *Agent) appendAfterHistory(entries []Entry) {
	for i, e := range entries {
		if e.Widget != nil {
			if a.widgets == nil {
				a.widgets = map[string]int{}
			}
			a.widgets[e.Widget.ID] = len(a.Entries) + i
		}
	}
	a.Entries = append(a.Entries, entries...)
}

func (a *Agent) ForgetTools() { a.toolIdx = map[string]int{} }

func (a *Agent) Working() bool { return a.State == Working }

func (a *Agent) Background() bool { return a.State == Background }

func (a *Agent) Done() bool { return a.State == Done }

func (a *Agent) Doing() string { return a.Activity }

func (a *Agent) SetDoing(act string) { a.Activity = act }

func (a *Agent) Turn() string { return a.turn }

func (a *Agent) SetTurn(id string) { a.turn = id }

func (a *Agent) EffortSeen() string { return a.effortSeen }

func (a *Agent) SetEffortSeen(effort string) { a.effortSeen = effort }

func (a *Agent) SetCost(usd float64) {
	a.procCost = usd
	a.Cost = a.costBase + usd
}

func (a *Agent) SetContextUsed(tokens int) { a.ctxUsed = tokens }

func (a *Agent) SetContextWindow(tokens int) { a.ctxWindow = tokens }

func (a *Agent) Tool(id string) (name, text string, ok bool) {
	i, ok := a.toolIdx[id]
	if !ok {
		return "", "", false
	}
	return a.Entries[i].Tool, a.Entries[i].Text, true
}

func (a *Agent) SetQuestions(id string, qs []driver.Question) {
	if i, ok := a.toolIdx[id]; ok {
		a.Entries[i].Questions = qs
	}
}

func (a *Agent) SetBackground(id string) {
	if i, ok := a.toolIdx[id]; ok {
		a.Entries[i].BG = true
	}
}

func (a *Agent) AddUser(text string, imgs []attach.Image) {
	a.addEntry(Entry{Kind: EntryUser, Text: text, Images: imgs})
}

func (a *Agent) AddNote(text string) { a.addEntry(Entry{Kind: EntryNote, Text: text}) }

func (a *Agent) AddError(text string) { a.addEntry(Entry{Kind: EntryError, Text: text}) }

func (a *Agent) Peer(name, body string) {
	if !a.Dispatcher() || strings.TrimSpace(body) == "" {
		return
	}
	a.addEntry(Entry{Kind: EntryUser, Text: fromSession(name, body), From: sessionOrigin + name})
	if !a.replaying && a.Meta.TurnBy == "background" {
		a.Meta.TurnBy = "session"
	}
}

func (a *Agent) Ask(x driver.Ask) { a.ask(&Pending{Ask: x}) }

func (a *Agent) DropAsks() []*driver.Ask {
	var out []*driver.Ask
	for _, p := range a.Pending {
		out = append(out, &p.Ask)
	}
	a.Pending = nil
	return out
}

func (a *Agent) WaitLimit(errText string) bool {
	now := clock()
	at, ok := limitResumeAt(errText, now)
	if ok {
		a.waitLimit(errText, at, now)
	}
	return ok
}

func (a *Agent) ChangesSoon() { a.hub.changesSoon(a) }

func (a *Agent) Sub(id string) *driver.Sub { return a.subs[id] }

func (a *Agent) Subs() iter.Seq2[string, *driver.Sub] { return maps.All(a.subs) }

func (a *Agent) AddSub(s *driver.Sub) {
	if a.subs == nil {
		a.subs = map[string]*driver.Sub{}
	}
	a.subs[s.ID] = s
	a.subOrder = append(a.subOrder, s.ID)
}

func (a *Agent) SubStarted(s *driver.Sub) {
	if a.hub != nil {
		a.hub.scripts.event("sub-started", a, map[string]any{"kind": kwv(s.Kind), "desc": s.Desc})
	}
}

func (a *Agent) Start(argv []string, onLine func([]byte)) (host.Proc, error) {
	m := a.meta()
	h := a.hub.hostFor(m.Host)
	if !h.IsLocal() && a.hub.quitting.Load() {
		return nil, errQuitting
	}
	hp, err := h.Start(host.Spec{Argv: argv, Dir: m.Cwd, Env: a.hub.sessionEnv(m),
		Low: a != a.hub.Dispatcher && a.hub.Settings().lowOn(m.Host), Key: m.ID, Note: a.hub.mcpToken(a)}, func(line []byte) {
		if line == nil {
			gapNote(a)
			return
		}
		onLine(line)
	})
	if err != nil {
		return nil, fmt.Errorf("start %s: %w", argv[0], err)
	}
	return hp, nil
}

func (a *Agent) Connected(on string) bool { return hostState(on) == host.Connected }

func (a *Agent) Host() host.Host { return a.hub.hostFor(a.meta().Host) }

func (a *Agent) Bin(name string) string {
	m := a.meta()
	return a.hub.binFor(m.Host, a.hub.sessionEnv(m), name)
}

func (a *Agent) CheckBin(name string) error {
	m := a.meta()
	return checkBinOn(a.hub, m.Host, m.Account, name)
}

func (a *Agent) ClaudeSignedIn() error { return claudeSignedIn(a.hub, a.meta()) }

func (a *Agent) LoginHint(agent, name, args, local string) string {
	m := a.meta()
	return loginHint(agent, m.Host, agentCommand(m.Host, a.hub.Settings().accountEnv(m.Host, m.Account), name, args), local)
}

func (a *Agent) Terminal(script string) string { return terminal(a.meta().Host, script) }

func (a *Agent) MCPArgs() []string {
	var args []string
	if a.extraArgs != nil {
		args = a.extraArgs()
	} else {
		args = a.hub.sessionMCPArgs(a)
	}
	if prefs := a.Preferences(); prefs != "" {
		if i := slices.Index(args, "--append-system-prompt"); i >= 0 {
			args[i+1] += "\n\n" + prefs
		} else {
			args = append(args, "--append-system-prompt", prefs)
		}
	}
	return args
}

func (a *Agent) MCPURL() string { return a.hub.sessionMCPURL(a) }

func (a *Agent) Chrome() bool { return a.hub.Settings().Chrome }

func (a *Agent) Instructions(tools bool) string {
	if a.Dispatcher() {
		return dispatcherPrompt
	}
	return a.hub.sessionInstructions(a.meta(), tools)
}

func (a *Agent) Limits(l driver.Limits) {
	a.mu.Lock()
	key := accountKey(a.Meta)
	a.mu.Unlock()
	a.hub.applyLimits(key, l)
}

func (a *Agent) Transcript() (io.ReadCloser, error) { return claudeTranscript(a.hub, a.Meta) }

func (a *Agent) Save() { a.hub.save() }
