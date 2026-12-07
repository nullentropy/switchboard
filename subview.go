package main

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"path"
	"path/filepath"
	"strings"
	"time"

	"github.com/nullentropy/caution"
	"switchboard/host"
)

const (
	subKeep    = 200
	subBackLog = 256 << 10
)

type subStep struct {
	Tool string
	Text string
}

func subSteps(line []byte) []subStep {
	var m struct {
		Type    string `json:"type"`
		Message struct {
			Content json.RawMessage `json:"content"`
		} `json:"message"`
	}
	if json.Unmarshal(line, &m) != nil || m.Type != "assistant" {
		return nil
	}
	var blocks []struct {
		Type  string         `json:"type"`
		Text  string         `json:"text"`
		Name  string         `json:"name"`
		Input map[string]any `json:"input"`
	}
	if json.Unmarshal(m.Message.Content, &blocks) != nil {
		return nil
	}
	var out []subStep
	for _, b := range blocks {
		switch b.Type {
		case "text":
			if t := strings.TrimSpace(b.Text); t != "" {
				out = append(out, subStep{Text: clip(oneLine(plain(t)), 280)})
			}
		case "tool_use":
			sum := claudeSummary(b.Name, b.Input)
			if b.Name == "SubagentHandback" {
				sum, _ = b.Input["message"].(string)
				sum = oneLine(sum)
			}
			out = append(out, subStep{Tool: toolName(b.Name), Text: clip(sum, 400)})
		}
	}
	return out
}

func subAgentFile(metas map[string][]byte, toolUseID string) string {
	for name, b := range metas {
		var m struct {
			ToolUseID string `json:"toolUseId"`
		}
		if json.Unmarshal(b, &m) == nil && m.ToolUseID == toolUseID {
			return strings.TrimSuffix(name, ".meta.json") + ".jsonl"
		}
	}
	return ""
}

type subTail struct {
	on, file string
	jsonl    bool
	off      int64
	part     []byte
	steps    []subStep
	total    int
}

func (t *subTail) poll(ctx context.Context) (bool, error) {
	h := hosts.get(t.on)
	st, err := h.Stat(ctx, t.file)
	if err != nil {
		return false, err
	}
	if st.Size < t.off {
		t.off, t.part, t.steps, t.total = 0, nil, nil, 0
	}
	if st.Size == t.off {
		return false, nil
	}
	skip := false
	if t.off == 0 && st.Size > subBackLog {
		t.off, skip = st.Size-subBackLog, true
	}
	changed := false
	for t.off < st.Size {
		size := int(min(st.Size-t.off, 1<<20))
		b, err := h.ReadAt(ctx, t.file, t.off, size)
		if err != nil || len(b) == 0 {
			return changed, err
		}
		t.off += int64(len(b))
		b = append(t.part, b...)
		end := bytes.LastIndexByte(b, '\n')
		if end < 0 {
			t.part = b
			continue
		}
		t.part = append([]byte(nil), b[end+1:]...)
		lines := bytes.Split(b[:end], []byte{'\n'})
		if skip {
			lines, skip = lines[1:], false
		}
		n := len(t.steps)
		for _, l := range lines {
			if t.jsonl {
				t.steps = append(t.steps, subSteps(l)...)
			} else {
				t.steps = append(t.steps, subStep{Text: clip(strings.TrimRight(string(l), "\r"), 400)})
			}
		}
		t.total += len(t.steps) - n
		changed = true
	}
	if !t.jsonl && len(t.part) > 0 {
		changed = true
	}
	if len(t.steps) > subKeep {
		t.steps = t.steps[len(t.steps)-subKeep:]
	}
	return changed, nil
}

func subFind(h *Hub, m Meta, s Sub) string {
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	conf := claudeConfigDir(h, m)
	if m.Host == "" {
		dir := filepath.Join(claudeProjectDirIn(conf, realPath(m.Cwd)), m.ID, "subagents")
		if s.Agent != "" {
			return filepath.Join(dir, "agent-"+s.Agent+".jsonl")
		}
		ents, _ := os.ReadDir(dir)
		metas := map[string][]byte{}
		for _, e := range ents {
			if strings.HasSuffix(e.Name(), ".meta.json") {
				metas[e.Name()], _ = os.ReadFile(filepath.Join(dir, e.Name()))
			}
		}
		if f := subAgentFile(metas, s.ID); f != "" {
			return filepath.Join(dir, f)
		}
		return ""
	}
	hh := hosts.get(m.Host)
	cwd, err := hh.RealPath(ctx, m.Cwd)
	if err != nil {
		cwd = path.Clean(m.Cwd)
	}
	dir := claudeProjectDirOn(conf, cwd) + "/" + m.ID + "/subagents"
	if s.Agent != "" {
		return dir + "/agent-" + s.Agent + ".jsonl"
	}
	out, _ := host.Output(ctx, hh, host.Cmd{Argv: []string{"sh", "-c", `grep -lF "\"toolUseId\":\"$1\"" "$2"/*.meta.json`, "sh", s.ID, dir}})
	if f, _, _ := strings.Cut(strings.TrimSpace(string(out)), "\n"); f != "" {
		return strings.TrimSuffix(f, ".meta.json") + ".jsonl"
	}
	return ""
}

func subsViewable(m Meta) bool {
	return m.Cloud == nil && (m.Provider == "" || m.Provider == "claude")
}

type subViewer struct {
	v      *View
	a      *Agent
	d      *caution.Node
	pick   *caution.Node
	head   *caution.Node
	scroll *caution.Node
	cmd    *caution.Node
	note   *caution.Node
	part   *caution.Node
	list   *caution.Node
	sel    Sub
	gone   bool
	pickID string
	tail   *subTail
	rows   []*caution.Node
	shown  int
	busy   bool
	gen    int
	textW  float64
}

func (v *View) openSubs(a *Agent, id string) {
	snap := a.Snapshot()
	subs := snap.Subs
	if !subsViewable(snap.Meta) || len(subs) == 0 {
		return
	}
	sv := &subViewer{v: v, a: a, sel: subs[0]}
	for _, s := range subs {
		if s.ID == id {
			sv.sel = s
		}
	}
	vw, vh := 1200.0, 800.0
	if v.s != nil {
		vw, vh = v.s.Viewport()
	}
	w, h := min(920, vw-120), max(360, vh-160)
	sv.textW = w - 40 - 106 - 16
	sv.pick = caution.HStack().Gap(6).Align("center")
	sv.head = caution.Label("").FontSize(12).Color("$inkDim")
	sv.cmd = caution.Label("").FontSize(12).Mono().Color("$ink").Wrap().W(sv.textW + 106)
	sv.note = caution.Label("").FontSize(12).Color("$inkFaint")
	sv.part = caution.Label("").FontSize(12).Mono().Color("$ink").Wrap().W(sv.textW + 106)
	sv.list = caution.VStack().Gap(6).Align("stretch").Pad(2)
	sv.scroll = caution.Scroll().StickBottom().Kids(caution.VStack().Gap(8).Align("stretch").Kids(sv.cmd, sv.list, sv.part, sv.note))
	sv.d = caution.Dialog(snap.Meta.Title+": background work").CardSize(w, h).Kids(
		caution.VStack().Gap(8).Align("stretch").Anchor(caution.A{Left: px(20), Right: px(20), Top: px(14)}).Kids(sv.pick, sv.head),
		sv.scroll,
		caution.HStack().Anchor(caution.A{Right: px(20), Bottom: px(20)}).Kids(
			caution.Button("Close").OnClick(v.closeDialog)),
	)
	v.showDialog(sv.d)
	sv.choose(sv.sel)
}

func (sv *subViewer) choose(s Sub) {
	sv.sel, sv.gone, sv.tail, sv.shown, sv.rows = s, false, nil, 0, nil
	sv.gen++
	sv.list.Clear()
	sv.cmd.SetText("")
	sv.part.SetText("")
	sv.note.SetText("")
	if s.Kind != "agent" {
		sv.cmd.SetText(clip(s.Cmd, 600))
	}
	sv.pickID = ""
	sv.tick(sv.gen)
}

func (sv *subViewer) tick(gen int) {
	if sv.v.dialog != sv.d || gen != sv.gen {
		return
	}
	snap := sv.a.Snapshot()
	subs := snap.Subs
	sv.drawPick(subs)
	live := false
	for _, s := range subs {
		if s.ID == sv.sel.ID {
			live = true
			if s.Agent != "" || s.Out != "" {
				sv.sel.Agent, sv.sel.Out = s.Agent, s.Out
			}
		}
	}
	sv.gone = sv.gone || !live
	kind := map[string]string{"agent": "Agent", "command": "Command", "monitor": "Monitor"}[sv.sel.Kind]
	if !sv.sel.BG && sv.sel.Kind == "agent" {
		kind = "Helper"
	}
	when := "running " + elapsed(time.Since(sv.sel.Start))
	if sv.gone {
		when = "finished"
	}
	sv.head.SetText(kind + "  ·  " + sv.sel.Desc + "  ·  " + when)
	if !sv.busy {
		sv.busy = true
		go sv.read(gen, sv.tail, sv.sel, snap.Meta)
	}
	sv.v.later()(time.Second, func() { sv.tick(gen) })
}

func (sv *subViewer) read(gen int, t *subTail, s Sub, m Meta) {
	if t == nil {
		switch {
		case s.Kind == "agent":
			if f := subFind(sv.v.hub, m, s); f != "" {
				t = &subTail{on: m.Host, file: f, jsonl: true}
			}
		case s.Out != "":
			t = &subTail{on: m.Host, file: s.Out}
		}
	}
	var changed bool
	var err error
	var steps []subStep
	var part string
	var total int
	if t != nil {
		ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
		changed, err = t.poll(ctx)
		cancel()
		steps = append(steps, t.steps...)
		part = string(t.part)
		total = t.total
	}
	sv.v.s.Update(func() {
		sv.busy = false
		if gen != sv.gen {
			return
		}
		sv.tail = t
		switch {
		case t == nil && s.Kind == "agent":
			sv.note.SetText("Waiting for its transcript to appear.")
		case t == nil:
			sv.note.SetText("Claude Code did not record an output file for this " + s.Kind + ".")
		case err != nil && len(steps) == 0:
			sv.note.SetText("Nothing written yet.")
		case len(steps) == 0:
			sv.note.SetText("No steps yet.")
		default:
			sv.note.SetText("")
		}
		if changed {
			sv.draw(steps, total, part, !t.jsonl)
		}
	})
}

func (sv *subViewer) draw(steps []subStep, total int, part string, text bool) {
	if total < sv.shown {
		sv.list.Clear()
		sv.rows, sv.shown = nil, 0
	}
	for _, st := range steps[len(steps)-min(len(steps), total-sv.shown):] {
		var row *caution.Node
		switch {
		case text:
			row = caution.Label(st.Text).FontSize(12).Mono().Color("$ink").Wrap().W(sv.textW + 106).Selectable()
		case st.Tool == "":
			row = linkText(textSpans(st.Text), sv.v.openLink).FontSize(13).Color("$inkDim").W(sv.textW + 106).Selectable()
		default:
			row = caution.HStack().Gap(10).Align("start").Kids(
				caution.Label(st.Tool).FontSize(12).Weight(600).Color("$ink").W(96).Clips(),
				caution.Label(st.Text).FontSize(12).Mono().Color("$inkDim").Wrap().W(sv.textW).Selectable())
		}
		sv.rows = append(sv.rows, row)
		sv.list.Add(row)
	}
	for len(sv.rows) > subKeep {
		sv.rows[0].Remove()
		sv.rows = sv.rows[1:]
	}
	sv.shown = total
	if text {
		sv.part.SetText(clip(part, 400))
	}
}

func (sv *subViewer) drawPick(subs []Sub) {
	key := sv.sel.ID
	for _, s := range subs {
		key += "|" + s.ID
	}
	if key == sv.pickID {
		return
	}
	sv.pickID = key
	sv.pick.Clear()
	if len(subs) < 2 && (len(subs) == 0 || subs[0].ID == sv.sel.ID) {
		sv.pick.H(0)
		sv.scroll.Anchor(caution.A{Left: px(20), Right: px(20), Top: px(44), Bottom: px(64)})
		return
	}
	sv.pick.H(26)
	sv.scroll.Anchor(caution.A{Left: px(20), Right: px(20), Top: px(78), Bottom: px(64)})
	for _, s := range subs {
		s := s
		on := s.ID == sv.sel.ID
		bg, ink := "$panelAlt", "$inkDim"
		if on {
			bg, ink = "$control", "$ink"
		}
		sv.pick.Add(caution.Panel().H(24).Radius(6).Bg(bg).Border(map[bool]string{true: "$accent", false: "$edgeSoft"}[on], 1).Kids(
			caution.Label(clip(s.Desc, 28)).FontSize(12).Color(ink).Anchor(caution.A{Left: px(10), Right: px(10), CenterY: px(0)}),
			caution.Glass().HoverFill("$hover").Anchor(fill()).OnPick(func(_, _ float64, _ *caution.Node) { sv.choose(s) }),
		).W(textW(clip(s.Desc, 28), 12, false) + 20))
	}
}
