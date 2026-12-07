package main

import (
	"cmp"
	"fmt"
	"path/filepath"
	"slices"
	"strings"
)

func runAsMessage(operator, source, text string) string {
	tag := "[run as " + operator + "]"
	if source != "" {
		tag = fmt.Sprintf("[run as %s, hand off from %s]", operator, source)
	}
	return strings.TrimSpace(tag + " " + text)
}

const handoffTextCap = 4000

func (m *mcpServer) handOff(src *Agent, args map[string]any) error {
	s := src.Snapshot()
	str := func(k string) string { v, _ := args[k].(string); return strings.TrimSpace(v) }
	sameFolder := str("folder") == ""
	if sameFolder {
		args["folder"] = s.Meta.Cwd
		if str("host") == "" {
			args["host"] = cmp.Or(s.Meta.Host, hostLabel(""))
		}
	} else {
		sameFolder = filepath.Clean(str("folder")) == filepath.Clean(s.Meta.Cwd)
	}
	working := !slices.Contains([]State{Ended, Done, Failed, Interrupted}, s.State)
	branch := cmp.Or(s.Branch, s.Meta.WorkBranch)
	split := false
	if _, given := args["worktree"]; sameFolder && !given && s.Meta.Cloud == nil {
		switch {
		case !working:
			args["worktree"] = false
		case branch != "":
			args["worktree"] = true
			if str("base") == "" {
				args["base"] = branch
			}
			split = str("base") == branch
		}
	}
	args["prompt"] = handoffBrief(s, m.hub.work(src), str("prompt"), split)
	return nil
}

func handoffBrief(s Snapshot, w sessionWork, instruction string, split bool) string {
	var b strings.Builder
	fmt.Fprintf(&b, "You are taking over work from another Switchboard session, %q (%s). That session is left as it is, so do not expect it to change or answer.\n", s.Meta.Title, s.Meta.ID)
	line := func(k, v string) {
		if v != "" {
			fmt.Fprintf(&b, "\n%s: %s", k, v)
		}
	}
	line("Goal", s.Meta.Goal)
	folder := s.Meta.Cwd
	if s.Meta.Host != "" {
		folder += " on " + s.Meta.Host
	}
	line("Folder", folder)
	line("Branch", cmp.Or(s.Branch, s.Meta.WorkBranch))
	if split {
		fmt.Fprintf(&b, "\nIt was still working when this was handed off, so you have your own worktree branched from %s. Its uncommitted changes and anything it does from now on are not in your copy.", cmp.Or(s.Branch, s.Meta.WorkBranch))
	}
	block := func(k, v string) {
		if v = strings.TrimSpace(v); v != "" {
			fmt.Fprintf(&b, "\n\n%s:\n%s", k, clipRunes(v, handoffTextCap))
		}
	}
	block("Its first prompt", openingPrompt(s))
	block("Its last reply", lastReply(s.Entries))
	switch {
	case w.Err != "":
		fmt.Fprintf(&b, "\n\nWhat it changed is unknown: %s", w.Err)
	case len(w.Files) == 0:
		b.WriteString("\n\nIt edited no files.")
	default:
		b.WriteString("\n\nWhat it changed:")
		for _, f := range w.Files {
			fmt.Fprintf(&b, "\n- %s %s", f.Status, f.Path)
		}
	}
	if w.Merged && len(w.Files) > 0 {
		b.WriteString("\nIts branch is merged.")
	}
	if w.Left != "" {
		fmt.Fprintf(&b, "\nLeft in its worktree: %s", w.Left)
	}
	if len(w.Conflicts) > 0 {
		fmt.Fprintf(&b, "\nOther sessions also touched: %s", strings.Join(w.Conflicts, ", "))
	}
	if instruction == "" {
		instruction = "Carry on from where it stopped."
	}
	block("The user's instruction", instruction)
	return b.String()
}

func openingPrompt(s Snapshot) string {
	for _, e := range s.Entries {
		if e.Kind == EntryUser {
			return userLine(e)
		}
	}
	return s.Meta.Brief
}
