package main

import (
	"cmp"
	"fmt"
	"maps"

	"switchboard/repo"
)

func (a *Agent) changedFiles() map[string]bool {
	a.mu.Lock()
	defer a.mu.Unlock()
	files := map[string]bool{}
	for p := range a.Meta.Touched {
		files[p] = true
	}
	top := cmp.Or(a.Meta.Worktree, a.Meta.Repo)
	for p := range a.claims.Files {
		if top == "" {
			files[p] = true
		} else if rel, ok := relOn(a.Meta.Host, top, p); ok {
			files[rel] = true
		}
	}
	return files
}

func (a *Agent) lineClaims() repo.Claims {
	a.mu.Lock()
	defer a.mu.Unlock()
	c := repo.Claims{Name: a.Meta.Title, Files: map[string]*repo.Lines{}}
	for p, l := range a.claims.Files {
		c.Files[p] = &repo.Lines{Added: maps.Clone(l.Added), Removed: maps.Clone(l.Removed)}
	}
	return c
}

func canStage(m Meta) bool {
	return m.Repo != "" && m.Worktree == "" && m.Cloud == nil
}

func (h *Hub) StageSession(a *Agent) (repo.StageOut, error) {
	m := a.Snapshot().Meta
	if !canStage(m) {
		return repo.StageOut{}, fmt.Errorf("%s does not work in a shared checkout", m.Title)
	}
	var others []repo.Claims
	for _, b := range h.Agents() {
		if b == a || b == h.Dispatcher {
			continue
		}
		if o := b.Snapshot().Meta; o.Host == m.Host && o.Repo == m.Repo {
			others = append(others, b.lineClaims())
		}
	}
	out, err := repo.Direct{H: hosts.get(m.Host)}.StageSession(m.Cwd, a.lineClaims(), others)
	if err == nil {
		h.refreshChanges(a)
	}
	return out, err
}

func stagedText(title string, out repo.StageOut) string {
	if out.Hunks == 0 {
		return title + " has no unstaged changes to stage."
	}
	return fmt.Sprintf("Staged %s in %s from %s. Changes by other sessions stay unstaged.", plural(out.Hunks, "change"), plural(out.Files, "file"), title)
}

func plural(n int, word string) string {
	if n == 1 {
		return "1 " + word
	}
	return fmt.Sprintf("%d %ss", n, word)
}

func (v *View) stageSession(a *Agent) {
	title := a.Snapshot().Meta.Title
	go func() {
		out, err := v.hub.StageSession(a)
		v.s.Update(func() {
			if err != nil {
				v.updateDialog("Could not stage "+title, err.Error())
				return
			}
			v.updateDialog("Staged", stagedText(title, out))
		})
	}()
}
