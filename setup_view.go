package main

import (
	caution "github.com/nullentropy/caution"
)

type setupCarry struct {
	noMemory bool
	pending  *setupFile
	skip     map[string]bool
}

var setupGroupNotes = map[string]string{
	grpScripts: "Scripts run as soon as they are imported.",
	grpHosts:   "Enter how to reach each new host in Hosts.",
}

func (s *settingsView) openSetup(data []byte) {
	f, err := parseSetup(data)
	if err != nil {
		s.noteShareOn("General", "", err)
		return
	}
	s.carry.pending, s.carry.skip = &f, map[string]bool{}
	s.noteShareOn("General", "", nil)
}

func (p *settingsPane) moveSetup() {
	s := p.s
	p.section("Move to another computer", "")
	if s.carry.pending != nil {
		p.setupPreview(*s.carry.pending)
		return
	}
	p.row("Export setup", "Save your setup as one file to import on another computer. Logins, ssh details and folders stay here.",
		caution.Button("Export").OnClick(func() {
			b, err := exportSetup(s.v.hub, !s.carry.noMemory)
			s.saveExport("Switchboard setup", b, err)
		}))
	mem := caution.Checkbox("", !s.carry.noMemory)
	mem.OnToggle(func(b bool) { s.carry.noMemory = !b })
	p.row("Include operator memory", "Operators bring what they remember. Notes about a folder on this computer stay here.", mem)
	if windowed {
		p.row("Import setup", "Pick a file, or drop it on this window. You see what changes before anything does.",
			caution.Button("Import").OnClick(func() { s.chooseImport("Import setup") }))
	} else {
		p.row("Import setup", "Drop the file on this window. You see what changes before anything does.", caution.Panel())
	}
	p.setupNote()
}

func (p *settingsPane) setupNote() {
	s := p.s
	if s.note != "" && s.noteTab == settingsTabs[s.tab].name {
		p.body.Add(caution.Label(s.note).FontSize(12).Color(map[bool]string{true: "$stFail", false: "$inkDim"}[s.noteErr]).Wrap())
	}
}

func (p *settingsPane) setupPreview(f setupFile) {
	s := p.s
	plan := previewSetup(s.v.hub, f)
	cancel := caution.Button("Cancel").OnClick(func() {
		s.carry.pending = nil
		s.show()
	})
	shown := false
	for _, g := range setupGroups {
		lines := plan[g]
		if len(lines) == 0 {
			continue
		}
		shown = true
		text := rowText(g, setupGroupNotes[g])
		for _, l := range lines {
			text.Add(caution.Label(l).FontSize(12).Color("$inkDim").Wrap())
		}
		cb := caution.Checkbox("", !s.carry.skip[g])
		cb.OnToggle(func(b bool) { s.carry.skip[g] = !b })
		p.rowWith(text, cb)
	}
	if !shown {
		p.row("Nothing to import", "This computer already has everything in the file.", cancel)
		return
	}
	apply := caution.Button("Import").Primary().OnClick(func() {
		skip := s.carry.skip
		err := applySetup(s.v.hub, f, func(g string) bool { return !skip[g] })
		s.carry.pending = nil
		s.noteShareOn("General", "Imported the setup.", err)
	})
	p.body.Add(caution.Panel().Height(1).Bg("$edgeSoft"))
	p.body.Add(caution.HStack().Pad(12).Gap(8).Kids(caution.Panel().Grow(1), cancel, apply))
	p.setupNote()
}
