package main

import (
	"errors"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"unicode/utf8"
)

var claudeNoteName = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9_-]{0,127}\.md$`)
var claudeLines = regexp.MustCompile(`^([1-9][0-9]{0,5})-([1-9][0-9]{0,5})$`)

func claudePreference(h *Hub, repo, file, lines string) (string, error) {
	if !claudeNoteName.MatchString(file) || !filepath.IsLocal(file) || strings.EqualFold(file, "MEMORY.md") {
		return "", errors.New("choose one Claude memory note by filename")
	}
	if repo == "" {
		home, err := os.UserHomeDir()
		if err != nil || home == "" {
			return "", errors.New("can't locate the home folder")
		}
		repo = home
	}
	d := h.Dispatcher.meta()
	if d.Host != "" || d.Cloud != nil {
		return "", errors.New("Claude import requires a local dispatcher")
	}
	config := claudeConfigDir(h, d)
	project := filepath.Base(claudeProjectDirIn(config, realPath(repo)))
	data, err := readClaudeNote(config, project, file)
	if err != nil {
		return "", errors.New("can't read that Claude memory note in this scope")
	}
	body := strings.ReplaceAll(string(data), "\r\n", "\n")
	if lines != "" {
		span := claudeLines.FindStringSubmatch(lines)
		if span == nil {
			return "", errors.New("specify file lines as first-last")
		}
		first, _ := strconv.Atoi(span[1])
		last, _ := strconv.Atoi(span[2])
		parts := strings.Split(strings.TrimSuffix(body, "\n"), "\n")
		if last < first || last > len(parts) {
			return "", errors.New("line range outside the selected note")
		}
		body = strings.Join(parts[first-1:last], "\n")
	} else if rest, ok := strings.CutPrefix(body, "---\n"); ok {
		_, content, found := strings.Cut(rest, "\n---\n")
		if !found {
			return "", errors.New("incomplete Claude note header")
		}
		body = content
	}
	return strings.TrimSpace(body), nil
}

func readClaudeNote(config, project, file string) ([]byte, error) {
	dir, err := os.OpenRoot(config)
	if err != nil {
		return nil, err
	}
	defer dir.Close()
	for _, part := range []string{"projects", project, "memory"} {
		info, err := dir.Lstat(part)
		if err != nil || !info.IsDir() {
			return nil, os.ErrInvalid
		}
		child, err := dir.OpenRoot(part)
		if err != nil {
			return nil, err
		}
		defer child.Close()
		opened, err := child.Stat(".")
		if err != nil || !os.SameFile(info, opened) {
			return nil, os.ErrInvalid
		}
		dir = child
	}
	const limit = 64 << 10
	info, err := dir.Lstat(file)
	if err != nil || !info.Mode().IsRegular() || info.Size() > limit {
		return nil, os.ErrInvalid
	}
	f, err := dir.Open(file)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	opened, err := f.Stat()
	if err != nil || !os.SameFile(info, opened) {
		return nil, os.ErrInvalid
	}
	data, err := io.ReadAll(io.LimitReader(f, limit+1))
	if err != nil || len(data) > limit || !utf8.Valid(data) || strings.ContainsRune(string(data), 0) {
		return nil, os.ErrInvalid
	}
	return data, nil
}
