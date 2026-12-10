package main

import "testing"

func TestNextStep(t *testing.T) {
	for _, c := range []struct {
		dirty, ahead int
		pr           string
		want         finishStep
	}{
		{0, 0, "", stepEmpty},
		{0, 2, "", stepOpen},
		{0, -1, "", stepOpen},
		{3, 0, "", stepCommit},
		{3, 2, "", stepCommit},
		{0, 2, "open", stepShow},
		{1, 2, "open", stepCommitPush},
		{1, 2, "opened", stepCommitPush},
		{1, 2, "merged", stepShow},
		{0, 0, "closed", stepShow},
	} {
		if got := nextStep(c.dirty, c.ahead, c.pr); got != c.want {
			t.Errorf("nextStep(%d, %d, %q) = %d, want %d", c.dirty, c.ahead, c.pr, got, c.want)
		}
	}
}

func TestParseDraft(t *testing.T) {
	all := []string{"commit", "title", "body"}
	reply := "I read CLAUDE.md and the template.\n\n```\n<<<commit>>>\nFix login redirect\n\nKeeps the return URL.\n<<<title>>>\n  Fix login redirect  \n<<<body>>>\n## Summary\n\nKeeps the <<<return>>> URL.\n<<<end>>>\n```\n"
	d, err := parseDraft(reply, all)
	if err != nil {
		t.Fatal(err)
	}
	if d.commit != "Fix login redirect\n\nKeeps the return URL." || d.title != "Fix login redirect" || d.body != "## Summary\n\nKeeps the <<<return>>> URL." {
		t.Fatalf("got %+v", d)
	}
	d, err = parseDraft("<<<title>>>\nfirst\n<<<end>>>\n<<<title>>>\nsecond\n<<<body>>>\n<<<end>>>", []string{"title", "body"})
	if err != nil || d.title != "second" || d.body != "" {
		t.Fatalf("later block: %+v %v", d, err)
	}
	for _, bad := range []string{
		"Sure, here it is.",
		"<<<commit>>>\nFix\n<<<title>>>\nFix\n<<<body>>>\ncut off",
		"<<<commit>>>\n\n<<<end>>>",
	} {
		if _, err := parseDraft(bad, []string{"commit"}); err == nil {
			t.Errorf("parseDraft(%q) passed", bad)
		}
	}
}
