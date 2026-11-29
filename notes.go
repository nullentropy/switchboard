package main

import (
	"path/filepath"
	"strings"
)

func realPath(p string) string {
	rest := ""
	for dir := filepath.Clean(p); ; dir = filepath.Dir(dir) {
		if r, err := filepath.EvalSymlinks(dir); err == nil {
			return filepath.Join(r, rest)
		}
		if filepath.Dir(dir) == dir {
			return p
		}
		rest = filepath.Join(filepath.Base(dir), rest)
	}
}

func diffPaths(top, cwd, p string) []string {
	var out []string
	rel := func(abs string) {
		if r, err := filepath.Rel(realPath(top), realPath(abs)); err == nil && !strings.HasPrefix(r, "..") {
			out = append(out, filepath.ToSlash(r))
		}
	}
	if filepath.IsAbs(p) {
		rel(p)
		return out
	}
	rel(filepath.Join(cwd, p))
	return append(out, filepath.ToSlash(filepath.Clean(p)))
}
