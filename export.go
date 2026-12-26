package main

import (
	"fmt"
	"os"
	"strings"

	"switchboard/platform"
)

func transcriptMarkdown(s Snapshot, output bool) string {
	var b strings.Builder
	fmt.Fprintf(&b, "# %s\n", s.Meta.Title)
	agent := providerName(s.Meta.Provider)
	speaker, inList := "", false
	turn := func(who string) {
		inList = false
		if who != speaker {
			speaker = who
			fmt.Fprintf(&b, "\n## %s\n", who)
		}
	}
	for _, e := range s.Entries {
		switch e.Kind {
		case EntryUser:
			if strings.TrimSpace(userLine(e)) == "" {
				continue
			}
			turn("User")
			fmt.Fprintf(&b, "\n%s\n", strings.TrimSpace(userLine(e)))
		case EntryAssistant:
			if strings.TrimSpace(e.Text) == "" {
				continue
			}
			turn(agent)
			fmt.Fprintf(&b, "\n%s\n", strings.TrimSpace(e.Text))
		case EntryError:
			turn(agent)
			fmt.Fprintf(&b, "\nError: %s\n", strings.TrimSpace(e.Text))
		case EntryTool:
			if speaker != agent {
				turn(agent)
			}
			if !inList {
				b.WriteString("\n")
				inList = true
			}
			fmt.Fprintf(&b, "- %s\n", toolMarkdown(e))
			if output && e.Detail != "" && len(e.Questions) == 0 {
				fence := codeFence(e.Detail)
				fmt.Fprintf(&b, "\n  %s\n", fence)
				for ln := range strings.SplitSeq(trimLines(e.Detail, 40, 4000), "\n") {
					fmt.Fprintf(&b, "  %s\n", ln)
				}
				fmt.Fprintf(&b, "  %s\n\n", fence)
			}
		}
	}
	return b.String()
}

func toolMarkdown(e Entry) string {
	sum := e.Text
	code := func(s string) string {
		s = clip(s, 120)
		if strings.Contains(s, "`") {
			return "`` " + s + " ``"
		}
		return "`" + s + "`"
	}
	var line string
	switch e.Tool {
	case "Read":
		line = "Read " + sum
	case "Write":
		line = "Wrote " + sum
	case "Edit", "MultiEdit", "NotebookEdit":
		line = "Edited " + sum
	case "Delete":
		line = "Deleted " + sum
	case "Move":
		line = "Moved " + sum
	case "Bash":
		line = "Ran " + code(sum)
	case "Grep":
		line = "Searched for " + code(sum)
	case "Glob":
		line = "Listed files " + code(sum)
	case "WebFetch":
		line = "Fetched " + sum
	case "WebSearch":
		line = "Searched the web for " + sum
	case "Task", "Agent":
		line = "Started a helper: " + sum
	case "Skill":
		line = "Used the skill " + sum
	case "AskUserQuestion":
		var qs []string
		for _, q := range e.Questions {
			qs = append(qs, q.Question)
		}
		line = "Asked: " + strings.Join(qs, " ")
		if e.Detail != "" {
			line += " Answer: " + clip(e.Detail, 200)
		}
	default:
		line = strings.TrimSpace("Used " + e.Tool + " " + sum)
	}
	switch {
	case len(e.Diff) == 1:
		line += fmt.Sprintf(" (+%d -%d)", e.Diff[0].Added, e.Diff[0].Deleted)
	case len(e.Diff) > 1:
		var files []string
		for _, d := range e.Diff {
			files = append(files, fmt.Sprintf("%s (+%d -%d)", d.Path, d.Added, d.Deleted))
		}
		line += ": " + strings.Join(files, ", ")
	}
	if e.Failed {
		line += ", failed"
	}
	return strings.TrimSpace(line)
}

func codeFence(s string) string {
	fence := "```"
	for strings.Contains(s, fence) {
		fence += "`"
	}
	return fence
}

func (v *View) exportTranscript(a *Agent) string {
	v.hub.readArchived(a)
	return transcriptMarkdown(a.Snapshot(), false)
}

func (v *View) copyTranscript(a *Agent) {
	text := v.exportTranscript(a)
	v.s.Update(func() {
		v.s.WriteClipboard(text)
		v.toast("Copied the conversation.")
	})
}

func (v *View) saveTranscript(a *Agent) {
	data := []byte(v.exportTranscript(a))
	name := strings.TrimSuffix(shareFileName(a.meta().Title), ".json") + ".md"
	if !windowed || !platform.HasFileDialog {
		v.s.Update(func() {
			v.s.SaveFile(name, data)
			v.toast("Downloaded " + name + ".")
		})
		return
	}
	path, err := platform.ChooseSaveFile("Save as Markdown", name)
	if err == nil && path != "" {
		err = os.WriteFile(path, data, 0o644)
	}
	v.s.Update(func() {
		switch {
		case err != nil:
			v.toast(err.Error())
		case path != "":
			v.toast("Saved " + path + ".")
		}
	})
}
