package main

import (
	"cmp"
	"fmt"
	"maps"

	"switchboard/repo"
)

type changedCount struct {
	known     bool
	rev       int
	host, top string
	n         int
}

func (a *Agent) changedFileCount() int {
	a.mu.Lock()
	defer a.mu.Unlock()
	c := &a.files.changed
	top := cmp.Or(a.Meta.Worktree, a.Meta.Repo)
	if !c.known || c.rev != a.files.rev || c.host != a.Meta.Host || c.top != top {
		*c = changedCount{true, a.files.rev, a.Meta.Host, top, len(a.filesFrom(fromTouched|fromLines, top))}
	}
	return c.n
}

func (a *Agent) changedFiles() map[string]bool {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.filesFrom(fromTouched|fromLines, cmp.Or(a.Meta.Worktree, a.Meta.Repo))
}

type fileSource int

const (
	fromTouched fileSource = 1 << iota
	fromEdits
	fromLines
)

func (a *Agent) filesFrom(src fileSource, top string) map[string]bool {
	files := map[string]bool{}
	add := func(p string) {
		if top == "" {
			files[p] = true
		} else if rel, ok := relOn(a.Meta.Host, top, p); ok {
			files[rel] = true
		}
	}
	if src&fromTouched != 0 {
		for p := range a.Meta.Touched {
			files[p] = true
		}
	}
	if src&fromEdits != 0 {
		for p := range a.files.edited {
			add(joinOn(a.Meta.Host, a.Meta.Cwd, p))
		}
	}
	if src&fromLines != 0 {
		for p := range a.files.claims.Files {
			add(p)
		}
		for p := range a.files.shell {
			add(p)
		}
	}
	return files
}

func (a *Agent) lineClaims() repo.Claims {
	a.mu.Lock()
	defer a.mu.Unlock()
	c := repo.Claims{Name: a.Meta.Title, Files: map[string]*repo.Lines{}}
	for p, l := range a.files.claims.Files {
		c.Files[p] = &repo.Lines{Added: maps.Clone(l.Added), Removed: maps.Clone(l.Removed)}
	}
	for p, l := range a.files.shell {
		if have := c.Files[p]; have != nil {
			maps.Copy(have.Added, l.Added)
			maps.Copy(have.Removed, l.Removed)
			continue
		}
		c.Files[p] = &repo.Lines{Added: maps.Clone(l.Added), Removed: maps.Clone(l.Removed)}
	}
	return c
}

func canStage(m Meta) bool {
	return m.Repo != "" && m.Worktree == "" && m.Cloud == nil
}

func (h *Hub) StageSession(a *Agent) (repo.StageOut, error) {
	m := a.meta()
	if !canStage(m) {
		return repo.StageOut{}, fmt.Errorf("%s does not work in a shared checkout", m.Title)
	}
	var others []repo.Claims
	for _, b := range h.Agents() {
		if b == a || b == h.Dispatcher {
			continue
		}
		if o := b.meta(); o.Host == m.Host && o.Repo == m.Repo {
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
	switch {
	case out.Hunks > 0:
	case !out.Edited:
		return "Switchboard saw no edits by " + title + " in this checkout, so there is nothing to stage."
	case out.Staged > 0 && out.Committed:
		return "Nothing left to stage. " + title + "'s changes are already staged or already committed."
	case out.Staged > 0:
		return fmt.Sprintf("Nothing left to stage. %s by %s %s already staged.", plural(out.Staged, "change"), title, map[bool]string{true: "is", false: "are"}[out.Staged == 1])
	case out.Committed:
		return "Nothing left to stage. " + title + "'s changes are already committed."
	default:
		return "Nothing left to stage. " + title + "'s changes are no longer in the files."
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
	title := a.meta().Title
	go func() {
		out, err := v.hub.StageSession(a)
		v.s.Update(func() {
			if err != nil {
				v.updateDialog("Could not stage "+title, err.Error())
				return
			}
			head := "Staged"
			if out.Hunks == 0 {
				head = "Nothing to stage"
			}
			v.updateDialog(head, stagedText(title, out))
		})
	}()
}
