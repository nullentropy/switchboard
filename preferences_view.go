package main

import (
	"cmp"
	"maps"
	"path/filepath"
	"slices"
	"strings"

	"github.com/nullentropy/caution"
	"switchboard/platform"
)

func (p *settingsPane) preferences() {
	v := p.s.v
	p.section("General", "These preferences go to the provider for local sessions and the local dispatcher. Leave out secrets.")
	row := func(root string) {
		text := p.set.Preferences[root]
		p.row(cmp.Or(root, "All local projects"), cmp.Or(text, "You haven't set general preferences."),
			caution.Button("Edit").OnClick(func() { v.editPreference(root) }))
	}
	row("")
	p.section("Repositories", "Repository preferences override general ones in the selected local checkout and its worktrees.")
	for _, root := range slices.Sorted(maps.Keys(p.set.Preferences)) {
		if root != "" {
			row(root)
		}
	}
	folder := input("").Placeholder("Enter a local Git folder")
	controls := caution.HStack().Align("center").Gap(8).Kids(folder.Grow(1))
	if platform.HasFileDialog {
		controls.Add(caution.Button("Browse").OnClick(func() {
			go func() {
				path, err := platform.ChooseFolder("Choose a local repository")
				if err == nil && path != "" {
					v.s.Update(func() {
						if v.settings == p.s && p.s.pane == p {
							folder.SetValue(path)
						}
					})
				}
			}()
		}))
	}
	problem := caution.Label("").FontSize(12).Color("$stFail").Wrap()
	controls.Add(caution.Button("Open").OnClick(func() {
		path := expandHome(strings.TrimSpace(valueOf(folder)))
		if !filepath.IsAbs(path) {
			problem.SetText("Enter an absolute path to a Git repository.")
			return
		}
		go func() {
			root := repoRoot("", path)
			v.s.Update(func() {
				if v.settings != p.s || p.s.pane != p {
					return
				}
				if root == "" {
					problem.SetText("Couldn't find a Git repository in that folder.")
					return
				}
				v.editPreference(root)
			})
		}()
	}))
	p.body.Add(controls)
	p.body.Add(problem)
}

func (v *View) editPreference(root string) {
	text := v.hub.Settings().Preferences[root]
	field := caution.TextArea(text).Rows(10).Placeholder("How should agents work?").OnInput(func(string) {})
	problem := caution.Label("").FontSize(12).Color("$stFail")
	save := func() {
		if err := v.hub.replacePreference(root, text, valueOf(field)); err != nil {
			problem.SetText(err.Error())
			return
		}
		v.openSettings()
	}
	buttons := caution.HStack().Gap(8).Anchor(caution.A{Right: px(20), Bottom: px(20)})
	if text != "" {
		buttons.Add(caution.Button("Clear").OnClick(func() {
			field.SetValueNow("")
			field.Focus()
		}))
	}
	buttons.Add(caution.Button("Cancel").OnClick(v.openSettings))
	buttons.Add(caution.Button("Save").Primary().OnClick(save))
	v.showDialog(caution.Dialog("Edit preferences").CardSize(580, 420).Kids(
		caution.Label(cmp.Or(root, "All local projects and the local dispatcher")).FontSize(13).Wrap().Anchor(caution.A{Left: px(20), Right: px(20), Top: px(12)}),
		field.Anchor(caution.A{Left: px(20), Right: px(20), Top: px(62), Bottom: px(106)}),
		caution.Label("Separate memories with a blank line. Clear and save to remove them. You can save up to 4 KB.").FontSize(12).Color("$inkDim").Wrap().Anchor(caution.A{Left: px(20), Right: px(20), Bottom: px(78)}),
		problem.Anchor(caution.A{Left: px(20), Right: px(20), Bottom: px(58)}), buttons))
	field.Focus()
}
