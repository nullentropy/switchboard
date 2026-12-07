package main

import (
	"context"
	"os"
	"path/filepath"
	"testing"
)

func TestSubTail(t *testing.T) {
	metas := map[string][]byte{
		"agent-arthur.meta.json": []byte(`{"agentType":"general-purpose","toolUseId":"toolu_towel"}`),
		"agent-ford.meta.json":   []byte(`{"agentType":"Explore","toolUseId":"toolu_guide"}`),
		"agent-zaphod.meta.json": []byte(`not json`),
	}
	if got := subAgentFile(metas, "toolu_guide"); got != "agent-ford.jsonl" {
		t.Fatalf("match = %q", got)
	}
	if got := subAgentFile(metas, "toolu_marvin"); got != "" {
		t.Fatalf("no match = %q", got)
	}

	file := filepath.Join(t.TempDir(), "agent-ford.jsonl")
	write := func(s string) {
		f, err := os.OpenFile(file, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600)
		if err != nil {
			t.Fatal(err)
		}
		f.WriteString(s)
		f.Close()
	}
	write(`{"type":"user","message":{"content":"Find the answer"}}` + "\n" +
		`{"type":"assistant","message":{"content":[{"type":"text","text":"Asking Deep Thought."},{"type":"tool_use","name":"Bash","input":{"command":"deep-thought --ask"}}]}}` + "\n" +
		`{"type":"assistant","message":{"content":[{"type":"tool_use","name":"Read","input":{"file_path":"/heart/of`)
	tl := &subTail{file: file, jsonl: true}
	if _, err := tl.poll(context.Background()); err != nil {
		t.Fatal(err)
	}
	if len(tl.steps) != 2 || tl.steps[0].Text != "Asking Deep Thought." || tl.steps[1].Tool != "Bash" || tl.steps[1].Text != "deep-thought --ask" {
		t.Fatalf("steps = %+v", tl.steps)
	}
	write(`/gold.txt"}}]}}` + "\n")
	if _, err := tl.poll(context.Background()); err != nil {
		t.Fatal(err)
	}
	if len(tl.steps) != 3 || tl.steps[2].Tool != "Read" {
		t.Fatalf("after append = %+v", tl.steps)
	}
}
