package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"alloy/internal/localstate"
	"alloy/node"

	tea "charm.land/bubbletea/v2"
)

func TestCreateArguments(t *testing.T) {
	for _, tc := range []struct {
		args       []string
		path, name string
	}{
		{nil, "", ""},
		{[]string{"."}, ".", ""},
		{[]string{"my-project", "--name", "teralith"}, "my-project", "teralith"},
		{[]string{"--name", "electrum", "/some/path"}, "/some/path", "electrum"},
	} {
		path, name, err := parseCreateArgs(tc.args)
		if err != nil || path != tc.path || name != tc.name {
			t.Fatalf("%v = %q, %q, %v", tc.args, path, name, err)
		}
	}

	for _, args := range [][]string{{"one", "two"}, {"--name"}, {"--unknown"}, {"--name", "../escape"}, {"--name", "one", "--name", "two"}} {
		if _, _, err := parseCreateArgs(args); err == nil {
			t.Fatalf("accepted invalid args: %v", args)
		}
	}
}

func TestNamePromptCyclesShadowNames(t *testing.T) {
	m := newNamePrompt([]string{"teralith", "electrum", "invar"}, "/private/.alloy", func(string) bool { return true })
	if !strings.Contains(m.View().Content, "Tab: next name") {
		t.Fatal("missing concise tab hint")
	}

	updated, _ := m.Update(tea.KeyPressMsg{Code: tea.KeyTab})

	m = updated.(namePrompt)
	if m.input.Placeholder != "electrum" || m.input.Value() != "" {
		t.Fatal("tab did not cycle the shadow name")
	}

	updated, _ = m.Update(tea.KeyPressMsg{Code: tea.KeyEnter})
	if updated.(namePrompt).chosen != "electrum" {
		t.Fatal("enter did not accept the shadow name")
	}

	m = newNamePrompt([]string{"teralith", "electrum"}, "", func(string) bool { return true })

	updated, _ = m.Update(tea.KeyPressMsg{Code: tea.KeyTab, Mod: tea.ModShift})
	if updated.(namePrompt).input.Placeholder != "electrum" {
		t.Fatal("shift-tab did not cycle backward")
	}

	m.input.SetValue("my-custom-name")
	updated, _ = m.Update(tea.KeyPressMsg{Code: tea.KeyTab})

	m = updated.(namePrompt)
	if m.input.Value() != "my-custom-name" {
		t.Fatal("tab overwrote a custom name")
	}

	updated, _ = m.Update(tea.KeyPressMsg{Code: tea.KeyEnter})
	if updated.(namePrompt).chosen != "my-custom-name" {
		t.Fatal("custom name was not accepted")
	}
}

func TestNamePromptValidationAndCancel(t *testing.T) {
	m := newNamePrompt([]string{"teralith"}, "", func(name string) bool { return name != "taken" })
	for _, name := range []string{"../bad", "taken"} {
		m.input.SetValue(name)
		updated, _ := m.Update(tea.KeyPressMsg{Code: tea.KeyEnter})

		m = updated.(namePrompt)
		if m.err == nil || m.chosen != "" {
			t.Fatalf("accepted %q", name)
		}
	}

	updated, _ := m.Update(tea.KeyPressMsg{Code: tea.KeyEscape})
	if !updated.(namePrompt).canceled {
		t.Fatal("escape did not cancel")
	}
}

func TestCreateAtProjectPaths(t *testing.T) {
	root := testHome(t)

	project := filepath.Join(filepath.Dir(root), "project")
	if err := os.Mkdir(project, 0755); err != nil {
		t.Fatal(err)
	}

	if err := os.WriteFile(filepath.Join(project, "keep.txt"), []byte("user content"), 0644); err != nil {
		t.Fatal(err)
	}

	t.Chdir(project)
	command(t, "create", ".", "--name", "here")

	expected := filepath.Join(project, "here")
	if data, err := os.ReadFile(filepath.Join(expected, ".gitignore")); err != nil || string(data) != "*\n!server.json\n!.gitignore\n" {
		t.Fatal("project-local credentials are not ignored by Git")
	}

	dir, err := localstate.Directory(root, "here")
	if err != nil || dir != expected {
		t.Fatalf("project location = %q, %v", dir, err)
	}

	if info, err := os.Stat(project); err != nil || info.Mode().Perm() != 0755 {
		t.Fatal("project permissions changed")
	}

	if data, err := os.ReadFile(filepath.Join(project, "keep.txt")); err != nil || string(data) != "user content" {
		t.Fatal("project files changed")
	}

	n, err := node.New(node.Config{Name: "project-node", ServerName: "here"})
	if err != nil {
		t.Fatal(err)
	}

	if _, err := n.Publish(t.Context(), "project.created.v1", "hello"); err != nil {
		t.Fatal(err)
	}

	command(t, "here", "stop")
	command(t, "here", "start")

	other := filepath.Join(filepath.Dir(root), "another project")
	command(t, "create", other, "--name", "there")

	var servers []serverView
	if err := json.Unmarshal([]byte(command(t, "list", "--json")), &servers); err != nil {
		t.Fatal(err)
	}

	if len(servers) != 2 || servers[0].Directory != expected || !servers[0].Live || !servers[1].Live {
		t.Fatalf("servers = %+v", servers)
	}

	var out strings.Builder
	if err := Run(t.Context(), []string{"create", "--name", "here"}, nil, &out); err == nil {
		t.Fatal("accepted duplicate name across locations")
	}

	command(t, "create", "--name", "default-location")

	dir, err = localstate.Directory(root, "default-location")
	if err != nil || dir != filepath.Join(root, "default-location") {
		t.Fatal("default location changed")
	}
}
