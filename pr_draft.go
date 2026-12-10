package main

import (
	"cmp"
	"context"
	"errors"
	"slices"
	"strings"
	"time"
)

var (
	draftLimit = 10 * time.Minute
	draftTick  = 500 * time.Millisecond
)

type prDraft struct{ commit, title, body string }

func draftNeeds(cli string, step finishStep) []string {
	switch {
	case step == stepCommitPush || cli == "local":
		return []string{"commit"}
	case step == stepCommit:
		return []string{"commit", "title", "body"}
	}
	return []string{"title", "body"}
}

func draftPrompt(cli, branch, base string, step finishStep) string {
	noun := map[string]string{"gh": "pull request", "glab": "merge request"}[cli]
	var task string
	switch {
	case step == stepCommitPush:
		task = "commit the uncommitted changes in this worktree on " + branch + " and push them to its open " + noun
	case cli == "local" && step == stepCommit:
		task = "commit the uncommitted changes in this worktree on " + branch + ", then squash merge " + branch + " into " + base + " as one commit with the same message"
	case cli == "local":
		task = "squash merge " + branch + " into " + base + " as one commit"
	case step == stepCommit:
		task = "commit the uncommitted changes in this worktree on " + branch + ", then open a " + noun + " from " + branch + " into " + base
	default:
		task = "open a " + noun + " from " + branch + " into " + base
	}
	needs := draftNeeds(cli, step)
	what := map[string]string{"commit": "the commit message", "title": "the " + noun + " title", "body": "the " + noun + " description"}
	var names []string
	for _, n := range needs {
		names = append(names, what[n])
	}
	var b strings.Builder
	b.WriteString("[switchboard] The user is about to " + task + ". Write " + andList(names) + " for it.\n\n")
	b.WriteString("Follow this repository's conventions: its CLAUDE.md and any rules under .claude, ")
	if slices.Contains(needs, "body") {
		b.WriteString("its " + noun + " template if it has one (such as .github/pull_request_template.md), the style of recently merged " + noun + "s (")
		if cli == "glab" {
			b.WriteString("glab mr list --merged --per-page 10")
		} else {
			b.WriteString("gh pr list --state merged --limit 10 --json title,body")
		}
		b.WriteString("), ")
	}
	b.WriteString("and the style of recent commits on the base branch. Describe the change itself. Do not mention cost, which agent wrote it, the prompts, or Switchboard. Do not commit, push or open anything yourself.\n\n")
	b.WriteString("End your reply with exactly these marker lines, each section's text under its marker:\n\n")
	for _, n := range needs {
		b.WriteString("<<<" + n + ">>>\n...\n")
	}
	b.WriteString("<<<end>>>")
	return b.String()
}

func parseDraft(text string, needs []string) (prDraft, error) {
	got := map[string][]string{}
	cur, done := "", false
	for _, line := range strings.Split(text, "\n") {
		t := strings.TrimSpace(line)
		if name, ok := strings.CutPrefix(t, "<<<"); ok {
			if name, ok := strings.CutSuffix(name, ">>>"); ok && (name == "end" || slices.Contains([]string{"commit", "title", "body"}, name)) {
				if name == "end" {
					done = cur != ""
					cur = ""
					continue
				}
				cur, done = name, false
				got[name] = nil
				continue
			}
		}
		if cur != "" {
			got[cur] = append(got[cur], line)
		}
	}
	section := func(n string) string { return strings.TrimSpace(strings.Join(got[n], "\n")) }
	d := prDraft{commit: section("commit"), title: section("title"), body: section("body")}
	if !done {
		return d, errors.New("The session's reply did not end with the <<<end>>> marker")
	}
	for _, n := range needs {
		if !d.has([]string{n}) {
			return d, errors.New("The session's reply has no " + n + " section")
		}
	}
	return d, nil
}

func (d prDraft) has(needs []string) bool {
	for _, n := range needs {
		if n == "commit" && strings.TrimSpace(d.commit) == "" || n == "title" && strings.TrimSpace(d.title) == "" {
			return false
		}
	}
	return true
}

func (h *Hub) askDraft(ctx context.Context, a *Agent, prompt string, asked func()) (string, error) {
	tick := time.NewTicker(draftTick)
	defer tick.Stop()
	idle := func(s Snapshot) bool { return !s.State.busy() && s.State != NeedsYou }
	for !idle(a.Snapshot()) {
		select {
		case <-ctx.Done():
			return "", ctx.Err()
		case <-tick.C:
		}
	}
	from := len(a.Snapshot().Entries)
	a.SendFrom(prompt, "switchboard")
	asked()
	limit := time.NewTimer(draftLimit)
	defer limit.Stop()
	for {
		select {
		case <-ctx.Done():
			return "", ctx.Err()
		case <-limit.C:
			return "", errors.New("The session did not reply within 10 minutes")
		case <-tick.C:
		}
		s := a.Snapshot()
		if !sentFrom(s.Entries, from, prompt) || !idle(s) {
			continue
		}
		if s.State == Failed {
			return "", errors.New(cmp.Or(s.Err, "The session failed before it replied"))
		}
		var reply []string
		for _, e := range s.Entries[from:] {
			if e.Kind == EntryAssistant {
				reply = append(reply, e.Text)
			}
		}
		return strings.Join(reply, "\n"), nil
	}
}
