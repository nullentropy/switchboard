package main

import (
	"fmt"
	"strings"

	"switchboard/driver"
)

func (a *Agent) replacePendingUpdate() {
	last := len(a.queue) - 1
	key := a.queue[last].updateKey
	if key == "" || a.queue[last].ID == a.editing {
		return
	}
	for i := last - 1; i >= 0; i-- {
		q := a.queue[i]
		if q.From != "dispatcher" || q.edited || q.ID == a.editing {
			break
		}
		if q.updateKey == key {
			a.dropQueued(q.ID)
			break
		}
	}
}

type codexBatch struct {
	proc         *driver.Proc
	thread, turn string
	msgs         []Queued
	completed    bool
	turnError    string
}

func (a *Agent) claimCodexBatch() *codexBatch {
	if _, ok := a.drv.(*driver.Codex); !ok || len(a.queue) == 0 {
		return nil
	}
	if a.steering != nil || a.State != Working || !a.p.CanSteerCodex() || a.turn == "" || a.Meta.Thread == "" ||
		a.compacting || a.refl != nil || a.settingUp || a.stopAsked || a.replaying ||
		a.editing != 0 || len(a.Pending) != 0 || a.waitsForHost() || a.Meta.Cloud != nil {
		return nil
	}
	for _, q := range a.queue {
		if !q.canSteer || q.From != "dispatcher" || len(q.Images) != 0 {
			return nil
		}
	}
	a.steering = &codexBatch{proc: a.p, thread: a.Meta.Thread, turn: a.turn, msgs: a.queue}
	a.queue = nil
	return a.steering
}

func (a *Agent) deliverQueuedSteer(b *codexBatch) {
	a.changed()
	if _, err := a.sendCodexBatch(b); err != nil {
		m := a.meta()
		a.hub.queueReport(fmt.Sprintf("%s (%s) %s", m.Title, m.ID, err))
	}
}

func (a *Agent) sendCodexBatch(b *codexBatch) (string, error) {
	texts, _, _ := turnParts(b.msgs)
	text := strings.Join(texts, "\n\n")
	accepted, err := b.proc.SteerCodex(b.thread, b.turn, text)
	if accepted {
		a.checkpoint(b.msgs)
	}
	a.mu.Lock()
	a.steering = nil
	sameTurn := a.p == b.proc && a.turn == b.turn && a.Meta.Thread == b.thread
	switch {
	case err != nil:
		err = fmt.Errorf("Codex delivery uncertain (%w). Check read_session. Do not resend automatically. Message: %s", err, text)
		a.AddError(err.Error())
	case !accepted:
		for i := range b.msgs {
			b.msgs[i].canSteer = false
		}
		pending := a.queue
		a.queue = b.msgs
		for _, q := range pending {
			a.queue = append(a.queue, q)
			a.replacePendingUpdate()
		}
	default:
		a.noteOrigins(b.msgs, text)
		for i, q := range b.msgs {
			a.addEntry(Entry{Kind: EntryUser, Text: q.Text, From: "dispatcher", joined: i > 0})
		}
		if sameTurn && a.Meta.TurnBy == "user" {
			a.Meta.TurnBy = "user and dispatcher"
		}
	}
	if b.completed && sameTurn {
		a.TurnEnd(b.turnError)
	}
	a.mu.Unlock()
	a.changed()
	if !b.completed {
		go a.flush()
	}
	if err != nil {
		return "", err
	}
	if !accepted {
		return "Queued.", nil
	}
	return "Sent.", nil
}
