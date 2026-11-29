package main

import (
	"fmt"
	"log"
	"os"
	"path/filepath"
	"strings"
)

func demoRepo() string {
	dir := filepath.Join(os.TempDir(), "switchboard-demo", "heart-of-gold")
	if err := os.RemoveAll(dir); err != nil {
		return ""
	}
	if err := buildDemoRepo(dir); err != nil {
		log.Printf("demo repo: %v", err)
		return ""
	}
	return dir
}

func buildDemoRepo(dir string) error {
	write := func(name, body string) error {
		p := filepath.Join(dir, name)
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			return err
		}
		return os.WriteFile(p, []byte(body), 0o644)
	}
	var guide, guideNew strings.Builder
	for i := 1; i <= 8000; i++ {
		fmt.Fprintf(&guide, "entry %d: Mostly harmless.\n", i)
		fmt.Fprintf(&guideNew, "entry %d: Mostly harmless, though the Vogons disagree.\n", i)
	}
	var deep strings.Builder
	deep.WriteString("package deepthought\n\n")
	for i := 1; i <= 30; i++ {
		fmt.Fprintf(&deep, "// step %d of seven and a half million years\n", i)
	}
	deep.WriteString("func Answer() int { return 42 }\n")
	before := map[string]string{
		"src/drive/improbability.go": "package drive\n\nimport \"time\"\n\ntype Config struct {\n\tJumpMinutes int\n}\n\nfunc Jump(cfg Config) time.Duration {\n\treturn time.Duration(cfg.JumpMinutes) * time.Second\n}\n",
		"guide/entries.txt":          guide.String(),
		"docs/vogon-poetry.md":       "# Ode to a Small Lump of Green Putty\n\nOh freddled gruntbuggly,\nThy micturations are to me\nAs plurdled gabbleblotchits\nOn a lurgid bee.\n",
		"src/deep_thought.go":        deep.String(),
		".gitignore":                 "*.log\n",
	}
	for name, body := range before {
		if err := write(name, body); err != nil {
			return err
		}
	}
	env := []string{"GIT_AUTHOR_NAME=Slartibartfast", "GIT_AUTHOR_EMAIL=fjords@magrathea.example",
		"GIT_COMMITTER_NAME=Slartibartfast", "GIT_COMMITTER_EMAIL=fjords@magrathea.example"}
	for _, args := range [][]string{
		{"init", "-q", "-b", "fix-drive-timeout"},
		{"add", "-A"},
		{"-c", "commit.gpgsign=false", "commit", "-q", "--no-verify", "-m", "Before the drive fix"},
	} {
		if _, err := git(dir, env, args...); err != nil {
			return err
		}
	}
	after := map[string]string{
		"src/drive/improbability.go":      "package drive\n\nimport \"time\"\n\ntype Config struct {\n\tJumpMinutes int\n}\n\nfunc Jump(cfg Config) time.Duration {\n\treturn time.Duration(cfg.JumpMinutes) * time.Minute\n}\n",
		"src/drive/improbability_test.go": "package drive\n\nimport (\n\t\"testing\"\n\t\"time\"\n)\n\nfunc TestJumpLastsTheConfiguredTime(t *testing.T) {\n\tif got := Jump(Config{JumpMinutes: 42}); got != 42*time.Minute {\n\t\tt.Fatalf(\"got %v, want 42m\", got)\n\t}\n}\n",
		"guide/entries.txt":               guideNew.String(),
		"src/babel/fish.go":               "package babel\n\n// Translate puts a Babel fish in your ear.\nfunc Translate(s string) string {\n\treturn s\n}\n",
		"assets/towel.png":                "\x89PNG\r\n\x1a\n\x00\x00\x00\rIHDR\x00\x00\x00\x01\x00\x00\x00\x01\x08\x06\x00\x00\x00",
		"src/deep-thought/answer.go":      strings.Replace(deep.String(), "return 42", "return 6 * 7", 1),
		"drive.log":                       "ignored\n",
	}
	for name, body := range after {
		if err := write(name, body); err != nil {
			return err
		}
	}
	for _, name := range []string{"docs/vogon-poetry.md", "src/deep_thought.go"} {
		if err := os.Remove(filepath.Join(dir, name)); err != nil {
			return err
		}
	}
	return nil
}
