package main

import (
	"cmp"
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"time"

	"switchboard/host"
)

type toolArgs map[string]any

func (a toolArgs) str(k string) string {
	s, _ := a[k].(string)
	return strings.TrimSpace(s)
}

type toolHandler func(m *mcpServer, ctx context.Context, args toolArgs) (string, error)

type toolGroup func(m *mcpServer, ctx context.Context, name string, args map[string]any) (string, error)

var dispatcherCalls map[string]toolHandler

func init() { dispatcherCalls = dispatcherCallTable() }

func dispatcherCallTable() map[string]toolHandler {
	calls := map[string]toolHandler{
		"list_sessions":     (*mcpServer).listSessions,
		"read_session":      (*mcpServer).readSession,
		"search_sessions":   (*mcpServer).searchSessions,
		"start_session":     (*mcpServer).startSession,
		"set_goal_done":     (*mcpServer).setGoalDone,
		"remove_goal":       (*mcpServer).removeGoal,
		"send_message":      (*mcpServer).sendMessage,
		"answer_question":   (*mcpServer).answerQuestion,
		"session_changes":   (*mcpServer).sessionChanges,
		"session_summary":   (*mcpServer).sessionSummary,
		"export_session":    (*mcpServer).exportSession,
		"open_review":       (*mcpServer).openReview,
		"check_for_updates": (*mcpServer).checkForUpdates,
		"interrupt_session": (*mcpServer).interruptSession,
		"report_problem":    (*mcpServer).reportProblem,
		"work_since":        (*mcpServer).workSince,
		"rename_session":    (*mcpServer).renameSession,
		"stop_session":      (*mcpServer).stopSession,
		"archive_session":   (*mcpServer).archiveSession,
		"restore_session":   (*mcpServer).restoreSession,
		"remove_session":    (*mcpServer).removeSession,
		"system_load":       (*mcpServer).systemLoad,
		"list_hosts":        (*mcpServer).listHosts,
		widgetTool:          (*mcpServer).showWidget,
	}
	for _, g := range []struct {
		defs []map[string]any
		call toolGroup
	}{
		{themeToolDefs, func(m *mcpServer, _ context.Context, name string, args map[string]any) (string, error) {
			return m.themeCall(name, args)
		}},
		{spriteToolDefs, func(m *mcpServer, _ context.Context, name string, args map[string]any) (string, error) {
			return m.spriteCall(name, args)
		}},
		{uiToolDefs, func(m *mcpServer, _ context.Context, name string, args map[string]any) (string, error) {
			return m.uiCall(name, args)
		}},
		{scriptToolDefs, (*mcpServer).scriptCall},
		{operatorToolDefs, (*mcpServer).operatorCall},
		{preferenceToolDefs, (*mcpServer).preferenceCall},
	} {
		for _, d := range g.defs {
			name := d["name"].(string)
			calls[name] = func(m *mcpServer, ctx context.Context, args toolArgs) (string, error) {
				return g.call(m, ctx, name, args)
			}
		}
	}
	return calls
}

func (m *mcpServer) callCtx(ctx context.Context, name string, args map[string]any) (string, error) {
	m.hub.loading.Wait()
	call, ok := dispatcherCalls[name]
	if !ok {
		return "", fmt.Errorf("unknown tool %s", name)
	}
	return call(m, ctx, args)
}

func (m *mcpServer) systemLoad(_ context.Context, args toolArgs) (string, error) {
	return m.hub.loadReportFor(args.str("host"))
}

func (m *mcpServer) listHosts(context.Context, toolArgs) (string, error) {
	go m.hub.wantUsage()
	return jsonText(m.hub.hostRows())
}

func (m *mcpServer) showWidget(_ context.Context, args toolArgs) (string, error) {
	return m.hub.Dispatcher.ShowWidget(args)
}

func (m *mcpServer) listSessions(_ context.Context, args toolArgs) (string, error) {
	includeDone, _ := args["include_done"].(bool)
	includeArchived, _ := args["include_archived"].(bool)
	goal, state, folder, onHost := args.str("goal"), args.str("state"), args.str("folder"), args.str("host")
	if onHost == hostLabel("") {
		onHost = ""
	}
	folders := map[string]string{}
	folderOn := func(on string) string {
		f, ok := folders[on]
		if !ok {
			f = remoteHome(on, folder)
			folders[on] = f
		}
		return f
	}
	var out []map[string]any
	hidden := 0
	set := m.hub.Settings()
	all := m.hub.Agents()
	archived := m.hub.Archived()
	if includeArchived {
		all = append(all, archived...)
	}
	for _, a := range all {
		s := a.row()
		if _, given := args["host"]; given && s.Meta.Host != onHost {
			continue
		}
		if goal != "" && s.Meta.Goal != goal || state != "" && !stateMatches(s.State, state) ||
			folder != "" && !withinOn(s.Meta.Host, folderOn(s.Meta.Host), s.Meta.Cwd) && !withinOn(s.Meta.Host, folderOn(s.Meta.Host), s.Meta.Repo) {
			continue
		}
		done := m.hub.GoalDone(s.Meta.Goal)
		if done && !includeDone {
			hidden++
			continue
		}
		out = append(out, listedSession(s, set, done))
	}
	unlisted := 0
	if !includeArchived {
		unlisted = len(archived)
	}
	note := m.listNote(set, hidden, unlisted)
	switch {
	case len(all) == 0:
		return "The wall is empty. " + note, nil
	case len(out) == 0:
		return strings.TrimSpace("No sessions match. " + note), nil
	}
	b, err := json.Marshal(out)
	if err != nil {
		return "", err
	}
	return strings.TrimSpace(string(b) + "\n" + note), nil
}

func listedSession(s sessionRow, set Settings, goalDone bool) map[string]any {
	row := map[string]any{
		"id": s.Meta.ID, "title": s.Meta.Title, "agent": providerOf(s.Meta), "goal": s.Meta.Goal, "folder": s.Meta.Cwd, "branch": s.Branch,
		"state": s.State.String(), "activity": s.Activity, "permission_mode": s.Meta.Mode,
		"last_reply": s.LastReply, "from": s.Meta.TurnBy, "host": s.Meta.Host, "account": s.Meta.Account,
	}
	if o, ok := set.operator(s.Meta.Operator); ok {
		row["operator"] = o.Name
	}
	if s.Meta.Host != "" {
		row["host_state"] = hostState(s.Meta.Host).String()
	}
	if goalDone {
		row["goal_done"] = true
	}
	if !s.Meta.Archived.IsZero() {
		row["archived"] = s.Meta.Archived.Format(time.RFC3339)
	}
	for k, v := range row {
		if v == "" {
			delete(row, k)
		}
	}
	if !s.CostUnknown {
		row["cost_usd"] = fmt.Sprintf("%.2f", s.Cost)
	}
	if e := s.effort(); e != "" {
		row["effort"] = e
	}
	if len(s.Pending) > 0 {
		row["waiting_on_user"] = s.Waiting
	}
	if len(s.Queued) > 0 {
		row["pending_messages"] = len(s.Queued)
	}
	if bg := background(s.Subs); len(bg) > 0 {
		var list []map[string]any
		for _, b := range bg {
			list = append(list, map[string]any{"kind": b.Kind, "description": b.Desc, "running_seconds": int(time.Since(b.Start).Seconds())})
		}
		row["background"] = list
	}
	if s.State == Waiting {
		row["resumes_at"] = s.Meta.ResumeAt.Format(time.RFC3339)
	}
	return row
}

func (m *mcpServer) listNote(set Settings, hidden, archived int) string {
	note := ""
	switch {
	case hidden == 1:
		note = "1 session in done goals is not shown; pass include_done to list it."
	case hidden > 1:
		note = fmt.Sprintf("%d sessions in done goals are not shown; pass include_done to list them.", hidden)
	}
	if archived > 0 {
		if archived == 1 {
			note += " 1 session is archived; pass include_archived to list it."
		} else {
			note += fmt.Sprintf(" %d sessions are archived; pass include_archived to list them.", archived)
		}
	}
	return strings.TrimSpace(note + " Clean up setting: " + map[bool]string{true: "archive", false: "remove"}[set.cleanArchives()] + ". " + m.hub.worktreeNote())
}

func (m *mcpServer) readSession(_ context.Context, args toolArgs) (string, error) {
	a, err := m.findAny(args.str("session"))
	if err != nil {
		return "", err
	}
	m.hub.readArchived(a)
	limit := 20
	if f, ok := args["limit"].(float64); ok && f > 0 {
		limit = int(f)
	}
	s := a.Snapshot()
	es := s.Entries
	if len(es) > limit {
		es = es[len(es)-limit:]
	}
	var b strings.Builder
	fmt.Fprintf(&b, "%s (%s), %s", s.Meta.Title, s.Meta.ID, s.State)
	if !s.Meta.Archived.IsZero() {
		fmt.Fprintf(&b, ", archived %s", s.Meta.Archived.Local().Format("Mon 2 Jan 15:04"))
	}
	if o, ok := m.hub.Settings().operator(s.Meta.Operator); ok {
		fmt.Fprintf(&b, ", running as %s", o.Name)
	}
	if by := turnByName[s.Meta.TurnBy]; by != "" {
		fmt.Fprintf(&b, ", last turn from %s", by)
	}
	b.WriteString("\n")
	asked := false
	for _, e := range es {
		switch e.Kind {
		case EntryUser:
			fmt.Fprintf(&b, "\nUser: %s\n", userLine(e))
		case EntryAssistant:
			fmt.Fprintf(&b, "\nClaude: %s\n", e.Text)
		case EntryTool:
			fmt.Fprintf(&b, "  [%s]\n", strings.TrimSpace(e.Tool+" "+e.Text))
			writeQuestions(&b, e.Questions)
			if len(e.Questions) > 0 && e.Detail != "" {
				fmt.Fprintf(&b, "    Answer: %s\n", e.Detail)
			}
			if len(e.Questions) > 0 {
				asked = e.Detail == ""
			}
		case EntryError:
			fmt.Fprintf(&b, "\nError: %s\n", e.Text)
		case EntryWidget:
			fmt.Fprintf(&b, "  [widget %s]\n", widgetSummary(e))
		}
	}
	for _, p := range s.Pending {
		if len(p.Questions) == 0 {
			fmt.Fprintf(&b, "\nNow waiting on the user to allow %s\n", promptLine(p))
			continue
		}
		b.WriteString("\nNow waiting on the user to answer")
		if asked {
			b.WriteString(" the question above\n")
			continue
		}
		b.WriteString(":\n")
		writeQuestions(&b, p.Questions)
	}
	if c := s.Meta.Cloud; c != nil && len(s.Pending) > 0 {
		fmt.Fprintf(&b, "Only the user can settle it, in %s at %s\n", cloudName(c.Kind), c.URL)
	}
	for _, q := range s.Queued {
		if q.Sending {
			fmt.Fprintf(&b, "\nAwaiting Codex acknowledgment: %s\n", q.Text)
			continue
		}
		fmt.Fprintf(&b, "\nPending, not yet delivered: %s\n", q.Text)
	}
	return b.String(), nil
}

func (m *mcpServer) startSession(ctx context.Context, args toolArgs) (string, error) {
	ctx, err := m.scriptStart(ctx, args)
	if err != nil {
		return "", err
	}
	if ref := args.str("handoff_from"); ref != "" {
		src, err := m.find(ref)
		if err != nil {
			return "", err
		}
		if err := m.handOff(src, args); err != nil {
			return "", err
		}
	}
	op, err := m.applyOperator(args)
	if err != nil {
		return "", err
	}
	if args.str("title") == "" {
		return "", fmt.Errorf("a title is required: a few words naming the task")
	}
	on := args.str("host")
	if on == hostLabel("") {
		on = ""
	}
	if on == cloudHost {
		return m.startCloud(ctx, args, args.str, op)
	}
	meta, wt, err := m.startRequest(ctx, args, on, op)
	if err != nil {
		return "", err
	}
	return m.startOn(ctx, meta, wt)
}

func (m *mcpServer) startRequest(ctx context.Context, args toolArgs, on string, op Operator) (Meta, bool, error) {
	dir, err := m.hub.startFolder(on, args.str("folder"))
	if err != nil {
		return Meta{}, false, err
	}
	account, ok := m.hub.Settings().resolveAccount(on, args.str("account"))
	if !ok {
		return Meta{}, false, fmt.Errorf("%s has no account named %q; list_hosts shows the accounts", hostLabel(on), account)
	}
	prompt := args.str("prompt")
	if prompt == "" {
		return Meta{}, false, fmt.Errorf("a prompt is required")
	}
	mode := args.str("permission_mode")
	if err := checkDispatcherMode(mode); err != nil {
		return Meta{}, false, err
	}
	if mode == "" {
		mode = m.hub.policyMode(on, dir, cmp.Or(op.mode(), m.hub.Settings().Mode))
	}
	if err := m.hub.checkPolicyMode(on, dir, mode); err != nil {
		return Meta{}, false, err
	}
	goal := args.str("goal")
	if capped, why := m.hub.goalCapped(goal, repoAt{on, repoRoot(on, dir)}); capped {
		return Meta{}, false, fmt.Errorf("not started: %s; tell the user, who can raise the cap in Settings > Agents or start the session themselves", why)
	}
	prov := strings.ToLower(args.str("agent"))
	if prov != "" && prov != "claude" && prov != "codex" && prov != "gemini" {
		return Meta{}, false, fmt.Errorf("unknown agent %q; use claude, codex or gemini", prov)
	}
	if prov == "" && checkBinOn(m.hub, on, account, "claude") != nil {
		prov = firstInstalled(func(p string) bool { return p != "claude" && checkBinOn(m.hub, on, account, p) == nil })
	}
	effort := strings.ToLower(args.str("effort"))
	if err := m.hub.checkEffort(prov, args.str("model"), effort); err != nil {
		return Meta{}, false, err
	}
	if err := checkBinOn(m.hub, on, account, prov); err != nil {
		return Meta{}, false, err
	}
	if err := m.hub.approveStart(ctx, prov, on, dir, mode, op); err != nil {
		return Meta{}, false, err
	}
	wt, given := args["worktree"].(bool)
	if !given {
		if wt, err = m.hub.wantsWorktree(on, dir); err != nil {
			return Meta{}, false, err
		}
	}
	return Meta{Provider: prov, Title: args.str("title"), Cwd: dir, Host: on, Account: account, Model: args.str("model"), Effort: effort, Mode: mode, Parent: startParent(ctx), Goal: goal, Brief: prompt, Base: args.str("base"), Operator: op.ID}, wt, nil
}

func (m *mcpServer) startOn(ctx context.Context, meta Meta, wt bool) (string, error) {
	on := meta.Host
	m.hub.slotMu.Lock()
	full := m.hub.slotFor(on, repoRoot(on, meta.Cwd))
	a, err := m.hub.New(meta, wt)
	if err == nil && full == "" {
		a.mu.Lock()
		a.claimed = true
		a.mu.Unlock()
	}
	m.hub.slotMu.Unlock()
	if err != nil {
		return "", err
	}
	onAgent(ctx, a)
	s := a.Status()
	where := s.Meta.Cwd
	if on != "" {
		where += " on " + on
	}
	if s.Meta.WorkBranch != "" {
		where += " on its own branch " + s.Meta.WorkBranch
	}
	a.mu.Lock()
	if a.startNote != "" {
		where += ". " + strings.TrimSuffix(a.startNote, ".")
	}
	a.mu.Unlock()
	if full != "" {
		m.hub.holdForSlot(a, startParent(ctx))
		return fmt.Sprintf("Queued %s (%s) in %s: %s. Its first prompt is held and it starts by itself when a session finishes its turn.", s.Meta.Title, s.Meta.ID, where, full), nil
	}
	go a.SendFrom(meta.Brief, startParent(ctx))
	return fmt.Sprintf("Started %s (%s) in %s.", s.Meta.Title, s.Meta.ID, where), nil
}

func (m *mcpServer) setGoalDone(_ context.Context, args toolArgs) (string, error) {
	goal := args.str("goal")
	if len(m.hub.goalSessions(goal)) == 0 {
		return "", fmt.Errorf("no session has the goal %q", goal)
	}
	done := true
	if b, ok := args["done"].(bool); ok {
		done = b
	}
	changed := m.hub.SetGoalDone(goal, done, false)
	switch {
	case done && changed:
		return fmt.Sprintf("Marked %s done and stopped its sessions.", goal), nil
	case done:
		return fmt.Sprintf("%s was already done.", goal), nil
	case changed:
		return fmt.Sprintf("Reopened %s.", goal), nil
	}
	return fmt.Sprintf("%s was already open.", goal), nil
}

func (m *mcpServer) removeGoal(_ context.Context, args toolArgs) (string, error) {
	goal := args.str("goal")
	if len(m.hub.goalSessions(goal)) == 0 {
		return "", fmt.Errorf("no session has the goal %q", goal)
	}
	for _, a := range m.hub.goalSessions(goal) {
		if err := reachable(a); err != nil {
			return "", fmt.Errorf("%s was not removed: %w", goal, err)
		}
	}
	if left := m.hub.goalLeftovers(goal); len(left) > 0 {
		return "", fmt.Errorf("%s was not removed: %s; ask the user what to do with that work", goal, strings.Join(left, "; "))
	}
	n := m.hub.RemoveGoal(goal, true, false)
	if waiting := len(m.hub.goalSessions(goal)); waiting > 0 {
		return fmt.Sprintf("Removed %d of %s's sessions. %s", n, goal, leaveAfterReflecting(waiting)), nil
	}
	return fmt.Sprintf("Removed %s and its %d sessions.", goal, n), nil
}

func (m *mcpServer) sendMessage(_ context.Context, args toolArgs) (string, error) {
	a, err := m.find(args.str("session"))
	if err != nil {
		return "", err
	}
	if capped, why := m.hub.goalCapped(a.meta().Goal); capped {
		return "", fmt.Errorf("not sent: %s; tell the user, who can raise the cap in Settings > Agents or message the session themselves", why)
	}
	deny, _ := args["deny_pending"].(bool)
	force, _ := args["force"].(bool)
	msg := Queued{Text: args.str("text"), From: "dispatcher", updateKey: args.str("update_key"), canSteer: !force}
	held, p, batch := a.queueMessage(msg, deny)
	if batch != nil {
		return a.sendCodexBatch(batch)
	}
	s := a.Status()
	title := s.Meta.Title
	switch {
	case p != nil && len(p.Questions) > 0 && force:
		return fmt.Sprintf("Queued: %s is waiting on the user's answer to a question, which force does not interrupt. Your message reaches it after the user answers.", title), nil
	case p != nil && len(p.Questions) > 0:
		return fmt.Sprintf("Queued: %s is waiting on the user's answer to a question. Your message reaches it after the user answers.", title), nil
	case p != nil:
		return fmt.Sprintf("Queued: %s is waiting on the user to allow %s. Your message reaches it after the user decides. To deny the prompt instead, send another message with deny_pending: true; both messages go together.", title, promptLine(p)), nil
	case held && s.Meta.Host != "" && hostState(s.Meta.Host) != host.Connected:
		return fmt.Sprintf("Queued: %s runs on %s, which is unreachable right now. The message is delivered when the host is back.", title, s.Meta.Host), nil
	case held && force && (s.State == Working || s.State == Starting):
		if slices.ContainsFunc(s.Queued, func(q Queued) bool { return q.Editing }) {
			return fmt.Sprintf("Queued: the user is editing a pending message for %s, so its turn was not interrupted. Your message reaches it when the user finishes and the turn ends.", title), nil
		}
		if a.interruptQueued() {
			return fmt.Sprintf("Sent: interrupted %s's turn. Your message, with any other pending messages, reaches it now.", title), nil
		}
		if a.reflecting() {
			return fmt.Sprintf("Queued: %s is writing what it learned to memory before it ends, which is not interrupted. Your message resumes it after that.", title), nil
		}
		return fmt.Sprintf("Queued: %s's turn cannot be interrupted right now, for example while it compacts its context. Your message reaches it when the turn ends.", title), nil
	case held:
		return "Queued.", nil
	}
	go a.SendFrom(args.str("text"), "dispatcher")
	return "Sent.", nil
}

func (m *mcpServer) answerQuestion(_ context.Context, args toolArgs) (string, error) {
	a, err := m.find(args.str("session"))
	if err != nil {
		return "", err
	}
	if err := reachable(a); err != nil {
		return "", err
	}
	s := a.Status()
	if c := s.Meta.Cloud; c != nil {
		return "", fmt.Errorf("%s runs in %s, where Switchboard cannot answer for the user; tell the user to answer it at %s", s.Meta.Title, cloudName(c.Kind), c.URL)
	}
	var p *Pending
	for _, q := range s.Pending {
		if len(q.Questions) > 0 {
			p = q
			break
		}
	}
	if p == nil {
		if len(s.Pending) > 0 {
			return "", fmt.Errorf("%s is not waiting on a question; it is waiting on the user to allow %s, which only the user can decide", s.Meta.Title, promptLine(s.Pending[0]))
		}
		return "", fmt.Errorf("%s is not waiting on a question", s.Meta.Title)
	}
	picks, err := questionAnswers(p.Questions, args["answers"])
	if err != nil {
		return "", err
	}
	if !a.Answer(p.ReqID, true, false, picks) {
		return "", fmt.Errorf("%s's question was answered or withdrawn before this answer reached it", s.Meta.Title)
	}
	return fmt.Sprintf("Answered. %s continues.", s.Meta.Title), nil
}

func (m *mcpServer) sessionChanges(_ context.Context, args toolArgs) (string, error) {
	var list []*Agent
	if goal := args.str("goal"); goal != "" {
		if list = m.hub.goalSessions(goal); len(list) == 0 {
			return "", fmt.Errorf("no session has the goal %q", goal)
		}
	} else {
		a, err := m.find(args.str("session"))
		if err != nil {
			return "", err
		}
		list = []*Agent{a}
	}
	var out []sessionWork
	for _, a := range list {
		out = append(out, m.hub.work(a))
	}
	return jsonText(out)
}

func (m *mcpServer) sessionSummary(_ context.Context, args toolArgs) (string, error) {
	a, err := m.find(args.str("session"))
	if err != nil {
		return "", err
	}
	return prSummary(a.Snapshot(), m.hub.work(a)), nil
}

func (m *mcpServer) exportSession(_ context.Context, args toolArgs) (string, error) {
	a, err := m.findAny(args.str("session"))
	if err != nil {
		return "", err
	}
	m.hub.readArchived(a)
	output, _ := args["output"].(bool)
	return transcriptMarkdown(a.Snapshot(), output), nil
}

func (m *mcpServer) checkForUpdates(context.Context, toolArgs) (string, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Minute)
	defer cancel()
	cur, tag, err := m.hub.FetchUpdate(ctx)
	if err != nil {
		return "", err
	}
	cur = strings.TrimPrefix(cur, "v")
	if tag == "" {
		return fmt.Sprintf("Switchboard %s is up to date.", cur), nil
	}
	return fmt.Sprintf("Switchboard %s is running and %s is downloaded and ready. Switchboard was not restarted. Tell the user the update is ready and that they restart Switchboard themselves when they choose, with the update button next to the Switchboard title or Restart to update in the command palette.", cur, strings.TrimPrefix(tag, "v")), nil
}

func (m *mcpServer) interruptSession(_ context.Context, args toolArgs) (string, error) {
	a, err := m.find(args.str("session"))
	if err != nil {
		return "", err
	}
	if err := reachable(a); err != nil {
		return "", err
	}
	a.Interrupt()
	return "Interrupted.", nil
}

func (m *mcpServer) reportProblem(_ context.Context, args toolArgs) (string, error) {
	if err := m.hub.openReport(args.str("what_happened")); err != nil {
		return "", err
	}
	return "The Report a problem window is open in Switchboard with the description filled in. Tell the user to check what it includes and press Open on GitHub to file the issue with their GitHub account.", nil
}

func (m *mcpServer) workSince(_ context.Context, args toolArgs) (string, error) {
	from, to, err := workWindow(args.str("since"), args.str("until"), time.Now())
	if err != nil {
		return "", err
	}
	return m.hub.workSince(from, to), nil
}

func (m *mcpServer) renameSession(_ context.Context, args toolArgs) (string, error) {
	a, err := m.find(args.str("session"))
	if err != nil {
		return "", err
	}
	title := args.str("title")
	if title == "" {
		return "", fmt.Errorf("a title is required: a few words naming the task")
	}
	m.hub.Rename(a, title)
	return fmt.Sprintf("Renamed %s to %s.", a.meta().ID, title), nil
}

func (m *mcpServer) stopSession(_ context.Context, args toolArgs) (string, error) {
	return m.eachSession(args, false, func(a *Agent) (string, error) {
		if a == m.hub.Dispatcher {
			return "", fmt.Errorf("the dispatcher cannot be stopped")
		}
		if err := reachable(a); err != nil {
			return "", err
		}
		was := a.reflecting()
		a.Stop()
		if !was && a.reflecting() {
			return "Reflecting: it writes what it learned to memory, then ends by itself within 2 minutes.", nil
		}
		return "Ended.", nil
	})
}

func (m *mcpServer) archiveSession(_ context.Context, args toolArgs) (string, error) {
	return m.eachSession(args, false, func(a *Agent) (string, error) {
		if a == m.hub.Dispatcher {
			return "", fmt.Errorf("the dispatcher cannot be archived")
		}
		if err := reachable(a); err != nil {
			return "", err
		}
		m.hub.Archive(a)
		if a.reflecting() {
			return "Archiving it once its reflection ends.", nil
		}
		return "Archived.", nil
	})
}

func (m *mcpServer) restoreSession(_ context.Context, args toolArgs) (string, error) {
	a, err := m.findArchived(args.str("session"))
	if err != nil {
		return "", err
	}
	if !m.hub.Restore(a) {
		return "", fmt.Errorf("%s is no longer archived", a.meta().Title)
	}
	return "Restored to the wall as Ended. A message resumes it.", nil
}

func (m *mcpServer) removeSession(_ context.Context, args toolArgs) (string, error) {
	return m.eachSession(args, true, func(a *Agent) (string, error) {
		if a == m.hub.Dispatcher {
			return "", fmt.Errorf("the dispatcher cannot be removed")
		}
		if err := reachable(a); err != nil {
			return "", err
		}
		s := a.Status()
		reflecting := a.reflecting()
		if s.State != Ended && !reflecting {
			return "", fmt.Errorf("%s is %s; stop it first, only an Ended session can be removed", s.Meta.Title, s.State)
		}
		if s.Meta.Worktree != "" && m.hub.worktreeHeir(a, s.Meta) == nil {
			left, err := worktreeLeftovers(s.Meta)
			if err != nil {
				return "", fmt.Errorf("could not check %s's worktree at %s, so it was not removed: %v", s.Meta.Title, shortPathOn(s.Meta.Host, worktreeTop(s.Meta)), err)
			}
			if left != "" {
				return "", fmt.Errorf("%s's worktree at %s on branch %s has %s, so it was not removed; ask the user what to do with that work", s.Meta.Title, shortPathOn(s.Meta.Host, worktreeTop(s.Meta)), s.Meta.WorkBranch, left)
			}
		}
		m.hub.Remove(a, s.Meta.Worktree != "")
		if a.reflecting() {
			return "Removing it once its reflection ends.", nil
		}
		return "Removed.", nil
	})
}
