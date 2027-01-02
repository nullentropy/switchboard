package main

import (
	"encoding/json"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

type memoryClient struct {
	t    *testing.T
	m    *mcpServer
	path string
}

func memoryDispatcher(t *testing.T, state string) memoryClient {
	t.Helper()
	h := testHub(t, nil, state)
	h.loading.Wait()
	m := &mcpServer{hub: h, base: "/mcp/", tokens: map[string]*Agent{}, byAgent: map[*Agent]string{}}
	return memoryClient{t, m, m.launchURL(nil)}
}

func (c memoryClient) call(name string, args map[string]any, fail bool, approve func(*Pending) bool) string {
	c.t.Helper()
	done := make(chan map[string]any, 1)
	go func() {
		done <- rpc(c.t, c.m, c.path, "tools/call", map[string]any{"name": name, "arguments": args})
	}()
	var reply map[string]any
	d := c.m.hub.Dispatcher
	s := waitFor(c.t, d, name, func(s Snapshot) bool {
		select {
		case reply = <-done:
			return true
		default:
			return len(s.Pending) > 0
		}
	})
	if reply == nil {
		p := s.Pending[0]
		if approve == nil || p.Tool != name {
			d.Answer(p.ReqID, false, false, nil)
			c.t.Fatalf("unexpected approval for %s", p.Tool)
		}
		if !d.Answer(p.ReqID, approve(p), false, nil) {
			c.t.Fatal("missing approval")
		}
		reply = <-done
	} else if approve != nil {
		c.t.Fatalf("no approval for %s: %v", name, reply)
	}
	result, ok := reply["result"].(map[string]any)
	if !ok || (result["isError"] == true) != fail {
		c.t.Fatalf("%s: %v", name, reply)
	}
	return result["content"].([]any)[0].(map[string]any)["text"].(string)
}

func (c memoryClient) list(scope map[string]any) []preferenceEntry {
	c.t.Helper()
	var res struct{ Entries []preferenceEntry }
	if err := json.Unmarshal([]byte(c.call("list_memories", scope, false, nil)), &res); err != nil {
		c.t.Fatal(err)
	}
	return res.Entries
}

func claudeFixture(t *testing.T, dir, file, text string) string {
	t.Helper()
	folder := filepath.Join(claudeProjectDirIn(os.Getenv("CLAUDE_CONFIG_DIR"), realPath(dir)), "memory")
	if err := os.MkdirAll(folder, 0700); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(folder, file)
	if err := os.WriteFile(path, []byte(text), 0600); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestMemoryMigration(t *testing.T) {
	t.Setenv("CLAUDE_CONFIG_DIR", t.TempDir())
	home, err := os.UserHomeDir()
	if err != nil {
		t.Fatal(err)
	}
	root := testRepo(t)
	tree := filepath.Join(t.TempDir(), "Magrathea")
	if _, err := git(root, nil, "worktree", "add", "--detach", tree); err != nil {
		t.Fatal(err)
	}
	claudeFixture(t, home, "guide.md", "---\nname: Marvin\n---\nDon't panic\n\nBring a towel\n\nDon't panic\n")
	claudeFixture(t, root, "guide.md", "Zaphod\nDeep Thought\n42\nMarvin")
	state := filepath.Join(t.TempDir(), "state.json")
	c := memoryDispatcher(t, state)
	setPreference(t, c.m.hub, "", "Bring a towel")
	for _, scope := range []map[string]any{{"scope": "general"}, {"scope": "repo", "repo": tree}} {
		args := maps.Clone(scope)
		args["claude_file"] = "guide.md"
		want := "Don't panic"
		if scope["scope"] == "repo" {
			args["lines"] = "2-3"
			want = "Deep Thought\n42"
		}
		c.call("import_memory", args, false, func(p *Pending) bool {
			_, _, preview := approvalPreview(p)
			if !strings.Contains(preview, want) || strings.Contains(preview, "Marvin") || strings.Contains(preview, "Zaphod") {
				t.Errorf("preview %q", preview)
			}
			return true
		})
		c.call("import_memory", args, false, nil)
		entries := c.list(scope)
		if len(entries) == 0 || entries[len(entries)-1].Text != want {
			t.Fatal(entries)
		}
	}
	general := map[string]any{"scope": "general"}
	repo := map[string]any{"scope": "repo", "repo": root}
	all, local := c.list(general), c.list(repo)
	if len(all) != 2 || all[0].Text != "Bring a towel" || len(local) != 1 {
		t.Fatalf("general %v repo %v", all, local)
	}
	if c.m.hub.Settings().Preferences[repoRoot("", root)] != "Deep Thought\n42" {
		t.Fatal("worktree scope")
	}
	yes := func(*Pending) bool { return true }
	c.call("remove_memory", map[string]any{"scope": "general", "id": local[0].ID}, true, nil)
	c.call("update_memory", map[string]any{"scope": "repo", "repo": root, "id": local[0].ID, "text": "Mostly harmless"}, false, yes)
	c.call("remove_memory", map[string]any{"scope": "repo", "repo": tree, "id": local[0].ID}, true, nil)
	c.call("update_memory", map[string]any{"scope": "general", "id": all[0].ID, "text": "Pack two towels"}, false, yes)
	c.call("remove_memory", map[string]any{"scope": "general", "id": all[1].ID}, false, yes)
	c.m.hub.Close()
	c = memoryDispatcher(t, state)
	if got := c.list(general); len(got) != 1 || got[0].Text != "Pack two towels" {
		t.Fatal(got)
	}
	if got := c.list(repo); len(got) != 1 || got[0].Text != "Mostly harmless" {
		t.Fatal(got)
	}
	c.call("remove_memory", map[string]any{"scope": "repo", "repo": root, "id": c.list(repo)[0].ID}, false, yes)
	if len(c.m.hub.Settings().Preferences) != 1 {
		t.Fatal("empty scope kept")
	}
}

func TestMemoryApproval(t *testing.T) {
	c := memoryDispatcher(t, "")
	h := c.m.hub
	text := map[string]any{"scope": "general", "text": "Ford"}
	c.call("import_memory", text, true, func(*Pending) bool { return false })
	if len(h.Settings().Preferences) != 0 {
		t.Fatal("denied import saved")
	}
	c.call("import_memory", text, true, func(*Pending) bool { setPreference(t, h, "", "Trillian"); return true })
	if h.Settings().Preferences[""] != "Trillian" {
		t.Fatal("overwrote Settings")
	}
	c.call("import_memory", text, false, func(*Pending) bool { return true })
	if h.Settings().Preferences[""] != "Trillian\n\nFord" {
		t.Fatal(h.Settings().Preferences)
	}
	c.call("import_memory", map[string]any{"scope": "general", "text": "Zaphod"}, true, func(*Pending) bool { c.m.launchURL(nil); return true })
	if h.Settings().Preferences[""] != "Trillian\n\nFord" {
		t.Fatal("stale approval saved")
	}
}

func TestMemoryAccess(t *testing.T) {
	c := memoryDispatcher(t, "")
	h := c.m.hub
	setPreference(t, h, "", "Marvin")
	tools := toolNames(rpc(t, c.m, c.path, "tools/list", nil))
	for _, def := range preferenceToolDefs {
		if !slices.Contains(tools, def["name"].(string)) {
			t.Fatal(def["name"])
		}
	}
	check := func(path string) {
		t.Helper()
		other := memoryClient{t, c.m, path}
		names := toolNames(rpc(t, c.m, path, "tools/list", nil))
		for _, def := range preferenceToolDefs {
			name := def["name"].(string)
			if slices.Contains(names, name) {
				t.Fatal(name)
			}
			args := map[string]any{"scope": "general"}
			if name == "import_memory" || name == "update_memory" {
				args["text"] = "Ford"
			}
			if name == "remove_memory" || name == "update_memory" {
				args["id"] = "42"
			}
			if got := other.call(name, args, true, nil); strings.Contains(got, "Marvin") {
				t.Fatal("disclosed memory")
			}
		}
	}
	for _, meta := range []Meta{{}, {Operator: "Ford"}, {Host: "remote"}, {Cloud: &CloudRef{}}} {
		check(c.m.launchURL(newAgent(h, meta)))
	}
	d := h.Dispatcher
	d.mu.Lock()
	d.Meta.Host = "Betelgeuse"
	d.mu.Unlock()
	path := c.m.launchURL(nil)
	check(path)
	d.mu.Lock()
	d.Meta.Host = ""
	d.Meta.ID = "Arthur"
	d.mu.Unlock()
	check(path)
	d.mu.Lock()
	d.Meta.Cloud = &CloudRef{}
	d.mu.Unlock()
	check(c.m.launchURL(nil))
}

func TestMemoryValidation(t *testing.T) {
	t.Setenv("CLAUDE_CONFIG_DIR", t.TempDir())
	c := memoryDispatcher(t, "")
	home, _ := os.UserHomeDir()
	note := claudeFixture(t, home, "guide.md", "Deep Thought")
	target := filepath.Join(t.TempDir(), "Ford.md")
	if err := os.WriteFile(target, []byte("secret"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(target, filepath.Join(filepath.Dir(note), "link.md")); err != nil && os.PathSeparator == '/' {
		t.Fatal(err)
	}
	bad := []map[string]any{
		{"scope": "other", "text": "Ford"},
		{"scope": "repo", "text": "Ford"},
		{"repo": t.TempDir(), "text": "Ford"},
		{"scope": "repo", "repo": "~", "text": "Ford"},
		{"text": 42},
		{"text": " "},
		{"text": strings.Repeat("a", 4097)},
		{"text": "Ford", "claude_file": "guide.md"},
		{"text": "Ford", "path": target},
		{"claude_file": "guide.md", "lines": "0-1"},
		{"claude_file": "guide.md", "lines": "1-2"},
		{"claude_file": []string{"guide.md"}},
	}
	for _, file := range []string{"link.md", target, "../Ford.md", "*.md", "MEMORY.md", "guide.jsonl", "absent.md"} {
		bad = append(bad, map[string]any{"claude_file": file})
	}
	for _, args := range bad {
		if args["scope"] == nil {
			args["scope"] = "general"
		}
		if got := c.call("import_memory", args, true, nil); strings.Contains(got, "secret") {
			t.Fatal("disclosed file")
		}
	}
	c.call("list_memories", map[string]any{}, true, nil)
	if len(c.m.hub.Settings().Preferences) != 0 {
		t.Fatal("invalid import saved")
	}
}

func TestMemorySaveError(t *testing.T) {
	path := filepath.Join(t.TempDir(), "state.json")
	c := memoryDispatcher(t, path)
	if err := os.MkdirAll(filepath.Join(path+".tmp", "Magrathea"), 0700); err != nil {
		t.Fatal(err)
	}
	c.call("import_memory", map[string]any{"scope": "general", "text": "Always pack a towel"}, true, func(*Pending) bool { return true })
	if c.m.hub.Settings().Preferences[""] != "Always pack a towel" {
		t.Fatal("lost unsaved preference")
	}
}
