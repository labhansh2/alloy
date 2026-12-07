package main

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"alloy/internal/localstate"
	"alloy/internal/serverdefinition"
	"alloy/node"

	tea "charm.land/bubbletea/v2"
)

func assertDefaultServer(t *testing.T, root, name string) config {
	t.Helper()

	cfg, err := readConfig(root, name)
	if err != nil {
		t.Fatal(err)
	}

	if len(cfg.Resources) != 4 || len(cfg.HarnessProfiles) != 2 {
		t.Fatal("missing onboarding declarations", cfg.Definition)
	}

	resolved, err := cfg.Definition.Resolve()
	if err != nil {
		t.Fatal(err)
	}

	for _, tc := range []struct{ name, adapter, driver string }{
		{"openai", "openai", "openai"},
		{"openai-key", "openai", "api_key"},
		{"gemini", "google", "api_key"},
		{"anthropic", "anthropic", "api_key"},
	} {
		r := resolved.Resources[tc.name]
		if r.Kind != "provider" || r.Adapter != tc.adapter || r.Auth.Driver != tc.driver || r.Auth.Profile != "" || r.Auth.Source.Type != "managed" {
			t.Fatal("unexpected default provider authority", tc, r)
		}

		if tc.name == "openai" && r.Auth.Method != "browser" {
			t.Fatal("OpenAI no longer defaults to browser OAuth")
		}
	}

	for _, name := range []string{"codex", "opencode"} {
		if cfg.HarnessProfiles[name].Provider != "openai" {
			t.Fatal("harness default changed provider", name)
		}
	}

	states, err := authStates(t.Context(), root, cfg)
	if err != nil {
		t.Fatal(err)
	}

	for _, name := range cfg.Resources {
		if states[name].State != "setup_required" {
			t.Fatal("default provider was logged in or unavailable", name, states[name])
		}
	}

	browser, _ := resourceSelection(cfg, "openai")

	key, _ := resourceSelection(cfg, "openai-key")
	if browser == key {
		t.Fatal("browser and key defaults share credential authority")
	}

	return cfg
}

func TestFirstUseDefaultsAndLoginHint(t *testing.T) {
	for _, args := range [][]string{{"--json"}, {"list", "--json"}, {"create", "--name", "onboarding", "--json"}} {
		t.Run(strings.Join(args, " "), func(t *testing.T) {
			root := testHome(t)

			var out bytes.Buffer
			if err := Run(t.Context(), args, nil, &out); err != nil {
				t.Fatal(err)
			}

			var response struct {
				Data     []serverOverview `json:"data"`
				Warnings []string         `json:"warnings"`
			}
			if err := json.Unmarshal(out.Bytes(), &response); err != nil || len(response.Data) != 1 || !response.Data[0].Live || len(response.Warnings) != 1 || !strings.Contains(response.Warnings[0], "alloy login") {
				t.Fatal("missing running defaults/login warning", out.String(), err)
			}

			view := response.Data[0]

			cfg := assertDefaultServer(t, root, view.Name)
			if len(view.Resources.Providers) != 4 || len(view.Resources.HarnessProfiles) != 2 {
				t.Fatal("defaults hidden from overview", view.Resources)
			}

			text := command(t, "list")
			if !strings.Contains(text, "alloy login") || strings.Contains(text, "Include OpenAI") {
				t.Fatal("missing onboarding hint or unexpected opt-in prompt", text)
			}

			model := newOverviewModel(&app{root: root}, t.Context(), "")
			model.views = response.Data
			model.rebuild()

			if !strings.Contains(model.View().Content, "alloy login") {
				t.Fatal("dashboard hides onboarding hint")
			}

			command(t, view.Name, "providers", "remove", "anthropic")
			command(t, view.Name, "stop")
			command(t, "list")
			command(t, view.Name, "start")

			updated, err := readConfig(root, view.Name)
			if err != nil || len(updated.Resources) != 3 || updated.Account != cfg.Account {
				t.Fatal("restart/list reseeded removed defaults or changed identity", updated, err)
			}
		})
	}
}

func TestCleanServerCreation(t *testing.T) {
	root := testHome(t)

	var out bytes.Buffer
	if err := Run(t.Context(), []string{"create", "--clean", "--name", "empty", "--json"}, nil, &out); err != nil {
		t.Fatal(err)
	}

	var response struct {
		Warnings []string `json:"warnings"`
	}
	if err := json.Unmarshal(out.Bytes(), &response); err != nil || len(response.Warnings) != 0 {
		t.Fatal("clean server had login warning", out.String(), err)
	}

	cfg, err := readConfig(root, "empty")
	if err != nil || len(cfg.Resources) != 0 || len(cfg.HarnessProfiles) != 0 {
		t.Fatal("--clean did not create an empty server", cfg, err)
	}

	command(t, "empty", "stop")
	command(t, "empty", "start")

	if text := command(t, "list"); strings.Contains(text, "login required") {
		t.Fatal("empty server needs login", text)
	}

	cfg, err = readConfig(root, "empty")
	if err != nil || len(cfg.Resources) != 0 || len(cfg.HarnessProfiles) != 0 {
		t.Fatal("restart seeded clean server", cfg, err)
	}
}

func TestDefaultDefinitionsOwnTheirData(t *testing.T) {
	first := newServerDefinition("first", false)
	first.Resources["openai-key"].Auth.Driver = "changed"
	delete(first.Resources, "gemini")
	first.HarnessProfiles["codex"].Codex.Model = "changed"

	second := newServerDefinition("second", false)
	if second.Resources["openai-key"].Auth.Driver != "api_key" || len(second.Resources) != 4 || second.HarnessProfiles["codex"].Codex.Model != "" {
		t.Fatal("servers share mutable defaults")
	}

	data, err := json.Marshal(second)
	if err != nil {
		t.Fatal(err)
	}

	if _, err := serverdefinition.Decode(bytes.NewReader(data)); err != nil {
		t.Fatal("default definition is not valid portable JSON", err)
	}
}

func TestLoginWarningsReflectLocalAvailability(t *testing.T) {
	view := serverOverview{serverView: serverView{Name: "work"}, Resources: resourceGroups{Providers: []resourceView{{Name: "openai", Auth: "ready"}}}}
	if warnings := loginWarnings([]serverOverview{view}); len(warnings) != 0 {
		t.Fatal("ready connections still need login", warnings)
	}

	view.Resources.Providers[0].Auth = "setup_required"
	if warnings := loginWarnings([]serverOverview{view}); len(warnings) != 1 || !strings.Contains(warnings[0], "alloy login") {
		t.Fatal("missing login hint", warnings)
	}

	other := serverOverview{serverView: serverView{Name: "other"}}
	if warnings := loginWarnings([]serverOverview{view, other}); len(warnings) != 1 || !strings.Contains(warnings[0], "--server work") {
		t.Fatal("ambiguous multi-server onboarding hint", warnings)
	}

	view.Resources.Providers[0].Auth = "unknown"
	if warnings := loginWarnings([]serverOverview{view}); len(warnings) != 0 {
		t.Fatal("unknown readiness incorrectly claimed missing login", warnings)
	}
}

func TestCreateArguments(t *testing.T) {
	for _, tc := range []struct {
		args       []string
		path, name string
		clean      bool
	}{
		{nil, "", "", false},
		{[]string{"."}, ".", "", false},
		{[]string{"my-project", "--name", "teralith"}, "my-project", "teralith", false},
		{[]string{"--name", "electrum", "/some/path"}, "/some/path", "electrum", false},
		{[]string{"--clean"}, "", "", true},
		{[]string{"--clean", "--name", "empty", "."}, ".", "empty", true},
		{[]string{".", "--name", "empty", "--clean"}, ".", "empty", true},
	} {
		options, err := parseCreateArgs(tc.args)
		if err != nil || options.Path != tc.path || options.Name != tc.name || options.Clean != tc.clean {
			t.Fatalf("%v = %+v, %v", tc.args, options, err)
		}
	}

	for _, args := range [][]string{{"one", "two"}, {"--name"}, {"--unknown"}, {"--name", "../escape"}, {"--name", "one", "--name", "two"}, {"--clean", "--clean"}, {"--clean=true"}, {"--clean", "--name"}} {
		if _, err := parseCreateArgs(args); err == nil {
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
