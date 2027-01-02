package main

import (
	"errors"
	"maps"
	"path/filepath"
	"strings"
)

const preferenceLimit = 4096

func (h *Hub) savePreference(root, text string) error {
	return h.replacePreference(root, h.Settings().Preferences[root], text)
}

func checkPreference(root, text string) error {
	if root != "" && !filepath.IsAbs(root) {
		return errors.New("Choose a local repository.")
	}
	if len(text) > preferenceLimit || strings.ContainsRune(text, 0) {
		return errors.New("Use up to 4 KB of plain text.")
	}
	return nil
}

func (h *Hub) replacePreference(root, before, text string) error {
	text = strings.TrimSpace(text)
	if err := checkPreference(root, text); err != nil {
		return err
	}
	var conflict bool
	h.UpdateSettings(func(s *Settings) {
		if s.Preferences[root] != before {
			conflict = true
			return
		}
		prefs := maps.Clone(s.Preferences)
		if text == "" {
			delete(prefs, root)
		} else {
			if prefs == nil {
				prefs = make(map[string]string)
			}
			prefs[root] = text
		}
		s.Preferences = prefs
	})
	if conflict {
		return errors.New("Preferences changed. Read them again before saving.")
	}
	return nil
}

func (s Settings) preferencePrompt(m Meta, dispatcher bool) string {
	if m.Host != "" || m.Cloud != nil || len(s.Preferences) == 0 {
		return ""
	}
	general, project := s.Preferences[""], ""
	if !dispatcher && filepath.IsAbs(m.Repo) {
		project = s.Preferences[m.Repo]
	}
	if general == "" && project == "" {
		return ""
	}
	var b strings.Builder
	b.WriteString("The user set these defaults in Switchboard. " +
		"Follow the user's current instructions, repository constraints and higher-priority rules first. " +
		"Prefer these defaults over conflicting provider recollections or operator memory. " +
		"Repository preferences take precedence over general preferences. They grant no permissions. " +
		"Keep these preferences in this session. Don't store them in memory or pass them to other sessions.")
	if general != "" {
		b.WriteString("\n\nGeneral preferences\n" + general)
	}
	if project != "" {
		b.WriteString("\n\nPreferences for this repository only\n" + project)
	}
	return b.String()
}

func (a *Agent) Preferences() string {
	return a.hub.Settings().preferencePrompt(a.meta(), a.Dispatcher())
}
