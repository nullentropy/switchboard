package main

import (
	"bufio"
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"io/fs"
	"log"
	"os"
	"path/filepath"
	"sync"

	"switchboard/repo"
)

type shellLines map[string]*repo.Lines

type shellClaim struct {
	Path    string   `json:"path"`
	Added   []string `json:"added,omitempty"`
	Removed []string `json:"removed,omitempty"`
}

const shellClaimLines = 500

var shellClaimFiles sync.Mutex

func shellClaimsFile(h *Hub, id string) string {
	if h == nil || h.path == "" || id == "" {
		return ""
	}
	return filepath.Join(filepath.Dir(h.path), "shell-claims", id+".jsonl")
}

func (l shellLines) add(path string, added, removed []string) {
	have := l[path]
	if have == nil {
		have = &repo.Lines{Added: map[string]bool{}, Removed: map[string]bool{}}
		l[path] = have
	}
	for _, text := range added {
		have.Added[text] = true
	}
	for _, text := range removed {
		have.Removed[text] = true
	}
}

func (a *Agent) claimShell(files map[string]*repo.Lines) {
	a.mu.Lock()
	if a.files.shell == nil {
		a.files.shell = shellLines{}
	}
	var fresh []shellClaim
	for rel, l := range files {
		p := joinOn(a.Meta.Host, a.Meta.Repo, rel)
		have, known := a.files.shell[p], a.files.shell[p] != nil
		c := shellClaim{Path: p}
		for text := range l.Added {
			if !known || !have.Added[text] {
				c.Added = append(c.Added, text)
			}
		}
		for text := range l.Removed {
			if !known || !have.Removed[text] {
				c.Removed = append(c.Removed, text)
			}
		}
		if known && len(c.Added)+len(c.Removed) == 0 {
			continue
		}
		a.files.shell.add(p, c.Added, c.Removed)
		fresh = append(fresh, c)
	}
	file := shellClaimsFile(a.hub, a.Meta.ID)
	if len(fresh) > 0 {
		a.files.rev++
	}
	a.mu.Unlock()
	if err := appendShellClaims(file, fresh); err != nil {
		log.Printf("save shell claims to %s: %v", file, err)
	}
}

func encodeShellClaims(claims []shellClaim) []byte {
	var out bytes.Buffer
	enc := json.NewEncoder(&out)
	enc.SetEscapeHTML(false)
	for _, c := range claims {
		for first := true; first || len(c.Added)+len(c.Removed) > 0; first = false {
			part := shellClaim{Path: c.Path}
			n := min(len(c.Added), shellClaimLines)
			part.Added, c.Added = c.Added[:n], c.Added[n:]
			n = min(len(c.Removed), shellClaimLines-n)
			part.Removed, c.Removed = c.Removed[:n], c.Removed[n:]
			_ = enc.Encode(part)
		}
	}
	return out.Bytes()
}

func appendShellClaims(file string, claims []shellClaim) error {
	if file == "" || len(claims) == 0 {
		return nil
	}
	shellClaimFiles.Lock()
	defer shellClaimFiles.Unlock()
	return appendFile(file, encodeShellClaims(claims))
}

func appendFile(file string, b []byte) error {
	if err := os.MkdirAll(filepath.Dir(file), 0o700); err != nil {
		return err
	}
	f, err := os.OpenFile(file, os.O_WRONLY|os.O_CREATE|os.O_APPEND, 0o600)
	if err != nil {
		return err
	}
	_, err = f.Write(b)
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	return err
}

func readShellClaims(file string) (shellLines, error) {
	if file == "" {
		return nil, nil
	}
	shellClaimFiles.Lock()
	defer shellClaimFiles.Unlock()
	f, err := os.Open(file)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	defer f.Close()
	out := shellLines{}
	r := bufio.NewReaderSize(f, 64<<10)
	for {
		line, err := r.ReadBytes('\n')
		if len(bytes.TrimSpace(line)) > 0 {
			var c shellClaim
			if json.Unmarshal(line, &c) == nil && c.Path != "" {
				out.add(c.Path, c.Added, c.Removed)
			}
		}
		if err == io.EOF {
			return out, nil
		}
		if err != nil {
			return out, err
		}
	}
}

func (a *Agent) loadShellClaims() bool {
	a.mu.Lock()
	file := shellClaimsFile(a.hub, a.Meta.ID)
	a.mu.Unlock()
	read, err := readShellClaims(file)
	if err != nil {
		log.Printf("read %s: %v", file, err)
	}
	if len(read) == 0 {
		return false
	}
	a.mu.Lock()
	if a.files.shell == nil {
		a.files.shell = shellLines{}
	}
	for p, l := range read {
		have := a.files.shell[p]
		if have == nil {
			a.files.shell[p] = l
			continue
		}
		for text := range l.Added {
			have.Added[text] = true
		}
		for text := range l.Removed {
			have.Removed[text] = true
		}
	}
	a.files.rev++
	a.mu.Unlock()
	return true
}

func (a *Agent) unloadShellClaims() {
	a.mu.Lock()
	a.files.shell = nil
	a.files.rev++
	a.mu.Unlock()
}

func removeShellClaims(h *Hub, id string) {
	if file := shellClaimsFile(h, id); file != "" {
		shellClaimFiles.Lock()
		_ = os.Remove(file)
		shellClaimFiles.Unlock()
	}
}

func moveShellClaims(h *Hub, from, to string) {
	src, dst := shellClaimsFile(h, from), shellClaimsFile(h, to)
	if src == "" || dst == "" || src == dst {
		return
	}
	shellClaimFiles.Lock()
	defer shellClaimFiles.Unlock()
	b, err := os.ReadFile(src)
	if err != nil {
		return
	}
	if err := appendFile(dst, b); err != nil {
		log.Printf("move shell claims to %s: %v", dst, err)
		return
	}
	_ = os.Remove(src)
}

func migrateShellClaims(statePath string, raw []byte) {
	if !bytes.Contains(raw, []byte(`"shell":`)) {
		return
	}
	type claimed struct {
		ID    string     `json:"id"`
		Shell shellLines `json:"shell"`
	}
	var old struct {
		Sessions []claimed `json:"sessions"`
		Archived []claimed `json:"archived"`
	}
	if err := json.Unmarshal(raw, &old); err != nil {
		return
	}
	for _, m := range append(old.Sessions, old.Archived...) {
		if len(m.Shell) == 0 || m.ID == "" {
			continue
		}
		file := filepath.Join(filepath.Dir(statePath), "shell-claims", m.ID+".jsonl")
		if _, err := os.Stat(file); err == nil {
			continue
		}
		var claims []shellClaim
		for p, l := range m.Shell {
			c := shellClaim{Path: p}
			if l != nil {
				for text := range l.Added {
					c.Added = append(c.Added, text)
				}
				for text := range l.Removed {
					c.Removed = append(c.Removed, text)
				}
			}
			claims = append(claims, c)
		}
		if err := os.MkdirAll(filepath.Dir(file), 0o700); err != nil {
			log.Printf("move shell claims out of %s: %v", statePath, err)
			return
		}
		tmp := file + ".tmp"
		if err := os.WriteFile(tmp, encodeShellClaims(claims), 0o600); err != nil {
			log.Printf("move shell claims out of %s: %v", statePath, err)
			continue
		}
		if err := os.Rename(tmp, file); err != nil {
			log.Printf("move shell claims out of %s: %v", statePath, err)
		}
	}
}
