package main

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"path/filepath"
	"regexp"
	"strings"
)

type dispatcherToken struct{}

func (m *mcpServer) localDispatcher(ctx context.Context) bool {
	d := m.hub.Dispatcher.meta()
	if d.Host != "" || d.Cloud != nil || m.hub.Settings().DispatcherHost != "" {
		return false
	}
	token, _ := ctx.Value(dispatcherToken{}).(string)
	m.mu.Lock()
	defer m.mu.Unlock()
	return token != "" && token == m.disp && (m.dispID == "" || m.dispID == d.ID)
}

func preferenceTool(name, description string, fields map[string]any, required ...string) map[string]any {
	fields["scope"] = map[string]any{"type": "string", "enum": []string{"general", "repo"}, "description": "General applies to all local projects and the local dispatcher. Repo applies to one checkout and its worktrees."}
	fields["repo"] = strProp("For repo scope only, an absolute path inside the local Git repository.")
	schema := obj(fields, append([]string{"scope"}, required...)...)
	schema["additionalProperties"] = false
	return map[string]any{"name": name, "description": description, "inputSchema": schema}
}

var preferenceToolDefs = []map[string]any{
	preferenceTool("list_memories", "List the user's Switchboard preferences in one scope. Each paragraph has an id. Operator memories are private.", map[string]any{}),
	preferenceTool("import_memory", "Ask to append selected text or one Claude memory note. Blank lines separate memories. Skips duplicates. General reads Claude's home project. Repo reads the main checkout's project. The scope holds up to 4 KB.", map[string]any{
		"text":        strProp("Text the user selected. Omit when using claude_file."),
		"claude_file": strProp("One note filename such as comments.md in the matching Claude memory folder. No paths or indexes. Omit when using text."),
		"lines":       strProp("Optional inclusive file lines such as 11-15. Without this, import the note body."),
	}),
	preferenceTool("update_memory", "Ask to replace one paragraph. Use the exact id from list_memories for the same scope.", map[string]any{
		"id": strProp("Memory id."), "text": strProp("Replacement paragraph."),
	}, "id", "text"),
	preferenceTool("remove_memory", "Ask to remove one paragraph by its exact id from list_memories for the same scope.", map[string]any{"id": strProp("Memory id.")}, "id"),
}

type preferenceEntry struct {
	ID         string `json:"id"`
	Text       string `json:"text"`
	start, end int
}

var paragraphGap = regexp.MustCompile(`\r?\n(?:[ \t]*\r?\n)+`)

func preferenceEntries(root, body string) []preferenceEntry {
	out := []preferenceEntry{}
	offset := 0
	occurrences := map[string]int{}
	for _, part := range paragraphGap.Split(body, -1) {
		text := strings.TrimSpace(part)
		if text == "" {
			continue
		}
		start := offset + strings.Index(body[offset:], text)
		offset = start + len(text)
		id := sha256.Sum256([]byte(fmt.Sprintf("%s\x00%d\x00%s", root, occurrences[text], text)))
		occurrences[text]++
		out = append(out, preferenceEntry{fmt.Sprintf("%x", id[:10]), text, start, offset})
	}
	return out
}

func preferenceRoot(args toolArgs) (string, error) {
	_, hasRepo := args["repo"]
	switch args.str("scope") {
	case "general":
		if !hasRepo {
			return "", nil
		}
		return "", errors.New("omit repo for general preferences")
	case "repo":
		dir := args.str("repo")
		if filepath.IsAbs(dir) && !strings.HasPrefix(filepath.ToSlash(dir), "//") {
			if root := repoRoot("", dir); filepath.IsAbs(root) {
				return root, nil
			}
		}
		return "", errors.New("repo must name a local Git folder by absolute path")
	}
	return "", errors.New("scope must be general or repo")
}

func preferenceChange(root, body, name, text, id string) (string, error) {
	entries := preferenceEntries(root, body)
	text = strings.TrimSpace(strings.ReplaceAll(text, "\r\n", "\n"))
	if name != "remove_memory" && text == "" {
		return "", errors.New("select nonempty text")
	}
	seen := map[string]bool{}
	match := -1
	for i, e := range entries {
		seen[strings.ReplaceAll(e.Text, "\r\n", "\n")] = true
		if e.ID == id {
			match = i
		}
	}
	if name == "import_memory" {
		for _, e := range preferenceEntries(root, text) {
			if !seen[e.Text] {
				if body != "" {
					body += "\n\n"
				}
				body += e.Text
				seen[e.Text] = true
				if len(body) > preferenceLimit {
					return "", errors.New("the scope would exceed 4 KB")
				}
			}
		}
		return body, nil
	}
	if match < 0 {
		return "", errors.New("no matching memory in this scope. Use list_memories for its exact id")
	}
	e := entries[match]
	if name == "update_memory" {
		if paragraphGap.MatchString(text) {
			return "", errors.New("use one paragraph for a replacement")
		}
		if seen[text] && text != e.Text {
			return "", errors.New("that memory already exists")
		}
	} else if match+1 < len(entries) {
		e.end = entries[match+1].start
	} else if match > 0 {
		e.start = entries[match-1].end
	}
	return body[:e.start] + text + body[e.end:], nil
}

func (m *mcpServer) preferenceCall(ctx context.Context, name string, args map[string]any) (string, error) {
	if !m.localDispatcher(ctx) {
		return "", errors.New("only the local dispatcher can manage preferences")
	}
	for _, def := range preferenceToolDefs {
		if def["name"] != name {
			continue
		}
		props := def["inputSchema"].(map[string]any)["properties"].(map[string]any)
		for k, v := range args {
			s, ok := v.(string)
			if props[k] == nil || !ok || strings.TrimSpace(s) == "" || strings.ContainsRune(s, 0) {
				return "", fmt.Errorf("invalid %s parameter %q", name, k)
			}
		}
	}
	a := toolArgs(args)
	root, err := preferenceRoot(a)
	if err != nil {
		return "", err
	}
	h := m.hub
	before := h.Settings().Preferences[root]
	if name == "list_memories" {
		return jsonText(map[string]any{"scope": a.str("scope"), "repo": root, "entries": preferenceEntries(root, before)})
	}
	if h.saves.off {
		return "", errors.New("Switchboard can't save settings")
	}
	text := a.str("text")
	if len(text) > preferenceLimit {
		return "", errors.New("use up to 4 KB of plain text")
	}
	target := "general preferences"
	if root != "" {
		target = "preferences for " + root
	}
	summary := ""
	switch name {
	case "import_memory":
		file, lines := a.str("claude_file"), a.str("lines")
		if (file == "") == (text == "") || file == "" && lines != "" {
			return "", errors.New("provide either text or one claude_file. Only a file accepts lines")
		}
		summary = "add to " + target
		if file != "" {
			text, err = claudePreference(h, root, file, lines)
			if err != nil {
				return "", err
			}
			summary = "import " + file
			if lines != "" {
				summary += " lines " + lines
			}
			summary += " into " + target
		}
	case "update_memory":
		summary = "edit memory " + a.str("id") + " in " + target
	case "remove_memory":
		summary = "remove memory " + a.str("id") + " from " + target
	default:
		return "", errors.New("unknown memory tool")
	}
	after, err := preferenceChange(root, before, name, text, a.str("id"))
	if err != nil {
		return "", err
	}
	if err = checkPreference(root, after); err != nil {
		return "", err
	}
	if before == after {
		return "Preferences already match.", nil
	}
	preview := "Before\n" + before + "\n\nAfter\n" + after
	ok, err := h.Dispatcher.askUser(ctx, name, summary, map[string]any{"memory": preview})
	if err != nil {
		return "", err
	}
	if !ok {
		return "", errors.New("the user declined the change. Wait for the user to ask again")
	}
	if ctx.Err() != nil || !m.localDispatcher(ctx) {
		return "", errors.New("dispatcher unavailable")
	}
	if root != "" {
		current, err := preferenceRoot(a)
		if err != nil || current != root {
			return "", errors.New("repository changed during approval")
		}
	}
	if err = h.replacePreference(root, before, after); err != nil {
		return "", err
	}
	if saveGap > 0 {
		h.saveNow()
	}
	h.saves.timerMu.Lock()
	failed := h.saves.err != ""
	h.saves.timerMu.Unlock()
	if failed {
		return "", errors.New("preferences apply in this window but Switchboard couldn't save settings to disk")
	}
	return "Saved " + target + ".", nil
}
