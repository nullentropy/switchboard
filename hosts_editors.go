package main

import (
	"fmt"
	"maps"
	"slices"
	"strings"

	"github.com/nullentropy/caution"
)

func input(value string) *caution.TextFieldNode {
	return caution.TextField(value).OnInput(func(string) {})
}

func removeButton(onClick func()) *caution.ButtonNode {
	return caution.IconButton(caution.IconTrash, "Remove").Color("$stFail").OnClick(onClick)
}

var agentFolders = []struct{ label, key string }{
	{"Claude folder", "CLAUDE_CONFIG_DIR"},
	{"Codex folder", "CODEX_HOME"},
	{"Gemini folder", "GEMINI_CLI_HOME"},
}

type varRow struct {
	key, val *caution.TextFieldNode
	node     *caution.StackNode
}

type accountRow struct {
	name    *caution.TextFieldNode
	folders []*caution.TextFieldNode
	vars    []*varRow
	varBox  *caution.StackNode
	node    *caution.StackNode
}

func accountsEditor(list []Account, on string) (node *caution.StackNode, read func() ([]Account, error)) {
	rowBox := caution.VStack().Gap(14).Align("stretch")
	var rows []*accountRow
	addVar := func(r *accountRow, k, val string) {
		vr := &varRow{key: input(k).Placeholder("NAME"), val: input(val).Placeholder("Value")}
		vr.node = caution.HStack().Gap(8).Align("center").Kids(vr.key.Width(150), vr.val.Grow(1),
			removeButton(func() {
				r.vars = slices.DeleteFunc(r.vars, func(x *varRow) bool { return x == vr })
				vr.node.Remove()
			}))
		r.vars = append(r.vars, vr)
		r.varBox.Add(vr.node)
	}
	add := func(a Account) {
		r := &accountRow{name: input(a.Name).Placeholder("Account name, such as work")}
		grid := caution.Grid([]caution.GridCol{{Fixed: 110}, {Grow: 1, Align: "stretch"}}).ColGap(8).RowGap(6)
		for _, f := range agentFolders {
			field := input(a.Env[f.key]).Placeholder("Default")
			r.folders = append(r.folders, field)
			grid.Kids(caution.Label(f.label).FontSize(12).Color("$inkDim"), field)
		}
		r.varBox = caution.VStack().Gap(6).Align("stretch")
		for _, k := range slices.Sorted(maps.Keys(a.Env)) {
			if !slices.ContainsFunc(agentFolders, func(f struct{ label, key string }) bool { return f.key == k }) {
				addVar(r, k, a.Env[k])
			}
		}
		r.node = caution.VStack().Gap(6).Align("stretch").Kids(
			caution.HStack().Gap(8).Align("center").Kids(r.name.Grow(1), removeButton(func() {
				rows = slices.DeleteFunc(rows, func(x *accountRow) bool { return x == r })
				r.node.Remove()
			})),
			grid,
			r.varBox,
			caution.HStack().Kids(caution.Button("Add a variable").OnClick(func() { addVar(r, "", "") })),
		)
		rows = append(rows, r)
		rowBox.Add(r.node)
	}
	for _, a := range list {
		add(a)
	}
	if len(rows) == 0 {
		add(Account{})
	}
	box := caution.VStack().Gap(14).Align("stretch").Kids(rowBox,
		caution.HStack().Kids(caution.Button("Add account").OnClick(func() { add(Account{}) })))
	read = func() ([]Account, error) {
		var out []Account
		for _, r := range rows {
			a := Account{Name: strings.TrimSpace(valueOf(r.name)), Env: map[string]string{}}
			for i, f := range agentFolders {
				if v := strings.TrimSpace(valueOf(r.folders[i])); v != "" {
					a.Env[f.key] = v
				}
			}
			for _, vr := range r.vars {
				k, v := strings.TrimSpace(valueOf(vr.key)), strings.TrimSpace(valueOf(vr.val))
				if k == "" && v == "" {
					continue
				}
				if k == "" {
					return nil, fmt.Errorf("the value %q in %s has no variable name", v, cmpOr(a.Name, "an account"))
				}
				a.Env[k] = v
			}
			if a.Name == "" && len(a.Env) == 0 {
				continue
			}
			if a.Name == "" {
				return nil, fmt.Errorf("an account on %s needs a name", hostLabel(on))
			}
			if strings.EqualFold(a.Name, defaultAccount) {
				return nil, fmt.Errorf("%s names the login used when no account is chosen; pick another name", defaultAccount)
			}
			if slices.ContainsFunc(out, func(b Account) bool { return b.Name == a.Name }) {
				return nil, fmt.Errorf("two accounts are named %s", a.Name)
			}
			if err := checkAccount(a); err != nil {
				return nil, err
			}
			out = append(out, a)
		}
		return out, nil
	}
	return box, read
}

type repoRow struct {
	local, remote *caution.TextFieldNode
	node          *caution.StackNode
}

func reposEditor(list []RepoMap) (node *caution.StackNode, read func() ([]RepoMap, error)) {
	box := caution.VStack().Gap(6).Align("stretch")
	rowBox := caution.VStack().Gap(6).Align("stretch")
	var rows []*repoRow
	add := func(r RepoMap) {
		row := &repoRow{local: input(r.Local).Placeholder("Folder on " + here), remote: input(r.Remote).Placeholder("Folder on the host")}
		row.node = caution.HStack().Gap(8).Align("center").Kids(row.local.Grow(1), row.remote.Grow(1),
			removeButton(func() {
				rows = slices.DeleteFunc(rows, func(x *repoRow) bool { return x == row })
				row.node.Remove()
			}))
		rows = append(rows, row)
		rowBox.Add(row.node)
	}
	for _, r := range list {
		add(r)
	}
	if len(rows) == 0 {
		add(RepoMap{})
	}
	box.Kids(rowBox, caution.HStack().Kids(caution.Button("Add repo").OnClick(func() { add(RepoMap{}) })))
	read = func() ([]RepoMap, error) {
		var out []RepoMap
		for _, r := range rows {
			l, rm := strings.TrimSpace(valueOf(r.local)), strings.TrimSpace(valueOf(r.remote))
			switch {
			case l == "" && rm == "":
				continue
			case l == "" || rm == "":
				return nil, fmt.Errorf("a repo needs both its folder on %s and its folder on the host", here)
			}
			out = append(out, RepoMap{Local: l, Remote: cleanRemote(rm)})
		}
		return out, nil
	}
	return box, read
}

func listEditor(values []string, placeholder, addLabel string, changed func()) (node *caution.StackNode, read func() []string) {
	rowBox := caution.VStack().Gap(6).Align("stretch")
	var fields []*caution.TextFieldNode
	add := func(v string) {
		f := caution.TextField(v).Placeholder(placeholder).OnInput(func(string) { changed() })
		var row *caution.StackNode
		row = caution.HStack().Gap(8).Align("center").Kids(f.Grow(1), removeButton(func() {
			fields = slices.DeleteFunc(fields, func(x *caution.TextFieldNode) bool { return x == f })
			row.Remove()
			changed()
		}))
		fields = append(fields, f)
		rowBox.Add(row)
	}
	for _, v := range values {
		add(v)
	}
	if len(fields) == 0 {
		add("")
	}
	node = caution.VStack().Gap(6).Align("stretch").Kids(rowBox, caution.HStack().Kids(caution.Button(addLabel).OnClick(func() { add("") })))
	read = func() []string {
		var out []string
		for _, f := range fields {
			if v := strings.TrimSpace(valueOf(f)); v != "" {
				out = append(out, v)
			}
		}
		return out
	}
	return node, read
}
