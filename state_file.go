package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"log"
	"os"
	"path/filepath"
	"time"
)

var saveGap = 2 * time.Second

func backupPath(path string) string { return path + ".bak" }

func keepAside(path string) (string, error) {
	aside := fmt.Sprintf("%s.unreadable-%s", path, time.Now().Format("20060102-150405"))
	return aside, os.Rename(path, aside)
}

func readState(path string) (saved, []byte, error) {
	var s saved
	b, err := os.ReadFile(path)
	if err != nil {
		return s, nil, err
	}
	if err := json.Unmarshal(b, &s); err != nil {
		return saved{}, b, err
	}
	return s, b, nil
}

type loadedState struct {
	saved  saved
	raw    []byte
	found  bool
	note   string
	frozen bool
}

func loadState(path string) loadedState {
	s, raw, err := readState(path)
	if err == nil {
		return loadedState{saved: s, raw: raw, found: true}
	}
	missing := errors.Is(err, fs.ErrNotExist)
	out := loadedState{}
	if !missing {
		log.Printf("read %s: %v", path, err)
		aside, mvErr := keepAside(path)
		if mvErr != nil {
			log.Printf("keep %s aside: %v", path, mvErr)
			out.frozen = true
			out.note = fmt.Sprintf("Switchboard could not read %s (%v) and could not move it aside (%v). Nothing is saved in this run", path, err, mvErr)
		} else {
			out.note = fmt.Sprintf("Switchboard could not read %s (%v). The file is kept as %s", path, err, filepath.Base(aside))
		}
	}
	if b, raw, bakErr := readState(backupPath(path)); bakErr == nil {
		out.saved, out.raw, out.found = b, raw, true
		if out.note != "" {
			out.note += ". Sessions and settings come from the last backup"
		}
	} else if out.note != "" && !out.frozen {
		out.note += ". Switchboard started with no sessions"
	}
	return out
}

func replaceFile(path string, b []byte) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	tmp := path + ".tmp"
	_ = os.Remove(tmp)
	f, err := os.OpenFile(tmp, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return err
	}
	_, err = f.Write(b)
	if err == nil {
		err = f.Sync()
	}
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		_ = os.Remove(tmp)
		return err
	}
	if _, err := os.Stat(path); err == nil {
		if err := os.Rename(path, backupPath(path)); err != nil {
			_ = os.Remove(tmp)
			return err
		}
	}
	return os.Rename(tmp, path)
}

func (h *Hub) save() {
	if h.path == "" || h.saves.off {
		return
	}
	if saveGap <= 0 {
		h.saveNow()
		return
	}
	h.saves.timerMu.Lock()
	if h.saves.timer == nil {
		h.saves.timer = time.AfterFunc(max(0, saveGap-time.Since(h.saves.at)), h.saveNow)
	}
	h.saves.timerMu.Unlock()
}

func (h *Hub) saveNow() {
	if h.path == "" || h.saves.off || !h.chores.enter() {
		return
	}
	defer h.chores.leave()
	h.saves.mu.Lock()
	defer h.saves.mu.Unlock()
	h.saves.timerMu.Lock()
	if h.saves.timer != nil {
		h.saves.timer.Stop()
		h.saves.timer = nil
	}
	h.saves.at = time.Now()
	h.saves.timerMu.Unlock()
	b, err := json.Marshal(h.savedState())
	if err == nil {
		err = replaceFile(h.path, b)
	}
	h.saves.timerMu.Lock()
	was := h.saves.err
	h.saves.err = ""
	if err != nil {
		h.saves.err = err.Error()
	}
	now := h.saves.err
	h.saves.timerMu.Unlock()
	if err != nil {
		log.Printf("save: %v", err)
	}
	if now != "" && was == "" {
		h.each(func(v *View) {
			v.s.Update(func() {
				v.toast("Switchboard could not save its sessions and settings: " + now + ". It keeps trying.")
			})
		})
	}
}

func (h *Hub) takeStateNote() string {
	h.mu.Lock()
	defer h.mu.Unlock()
	msg := h.saves.loadNote
	h.saves.loadNote = ""
	return msg
}
