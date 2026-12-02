package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"alloy/harness"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"
)

func TestResourceInspectionIsGroupedAndSafe(t *testing.T) {
	root := testHome(t)
	command(t, "create", "--name", "teralith")

	cfg, err := readConfig(root, "teralith")
	if err != nil {
		t.Fatal(err)
	}

	cfg.Resources = []string{"openai", "notion"}

	cfg.HarnessProfiles = map[string]harness.Profile{"notes": {Provider: "openai", MCP: []string{"notion"}, Codex: &harness.CodexOptions{Model: "sk-seeded-secret"}}}
	if err := localstateWriteConfig(root, cfg); err != nil {
		t.Fatal(err)
	}
	// No upstream credentials are configured. Inspection must still work.
	var groups resourceGroups
	if err := json.Unmarshal([]byte(command(t, "teralith", "resources", "--json")), &groups); err != nil {
		t.Fatal(err)
	}

	if len(groups.Providers) != 1 || len(groups.MCPs) != 1 || len(groups.HarnessProfiles) != 1 {
		t.Fatal(groups)
	}

	if groups.HarnessProfiles[0].Details != nil {
		t.Fatal("profile options leaked into summary")
	}

	text := command(t, "teralith", "--details")
	if !strings.Contains(text, "Harness profiles") || !strings.Contains(text, "State directory") || strings.Contains(text, "sk-seeded-secret") {
		t.Fatal(text)
	}

	for _, category := range []string{"providers", "mcps", "harness-profiles"} {
		name := map[string]string{"providers": "openai", "mcps": "notion", "harness-profiles": "notes"}[category]

		output := command(t, "teralith", category, "inspect", name, "--json")
		if strings.Contains(output, "sk-seeded-secret") {
			t.Fatal("inspection leaked seeded secret")
		}

		var resource resourceView
		if err := json.Unmarshal([]byte(output), &resource); err != nil || resource.Details == nil {
			t.Fatal(err, output)
		}
	}

	if err := Run(t.Context(), []string{"teralith", "providers", "inspect", "missing"}, nil, &bytes.Buffer{}); err == nil {
		t.Fatal("unknown resource succeeded")
	}

	invalid := resourceCatalog(config{HarnessProfiles: map[string]harness.Profile{"broken": {Provider: "missing", Codex: &harness.CodexOptions{}}}}, true)
	if len(invalid.HarnessProfiles[0].Details["problems"].([]string)) == 0 {
		t.Fatal("missing dependencies not reported")
	}
}

func TestInspectionRedactsKnownSecretLocations(t *testing.T) {
	value := map[string]any{"command": []string{"tool", "--token", "seeded-secret", "--api-key=another-secret", "https://user:password@example.test/a?key=query-secret"}, "token": "raw-secret", "text": "Bearer header-secret sk-key-secret\x1b[31m"}

	data, _ := json.Marshal(safeOutput(value))
	for _, secret := range []string{"seeded-secret", "another-secret", "password", "query-secret", "raw-secret", "header-secret", "sk-key-secret", "\\u001b"} {
		if strings.Contains(string(data), secret) {
			t.Fatal("secret/control escaped redaction", string(data))
		}
	}
}

func TestLoginAllContinuesAndCancels(t *testing.T) {
	cfg := config{Name: "teralith", Resources: []string{"openai", "gemini", "anthropic"}, SignedOut: []string{"gemini", "anthropic"}}
	visited := []string{}

	report, updated, failures := authenticateAll(t.Context(), cfg, func(ctx context.Context, name string) error {
		visited = append(visited, name)
		if name == "openai" {
			return errors.New("example failure")
		}

		return nil
	})
	if len(visited) != 3 || report.OK || len(failures) != 1 || len(updated.SignedOut) != 0 || report.Results[1].Status != "succeeded" {
		t.Fatal(report, updated, failures)
	}

	if len(cfg.SignedOut) != 2 {
		t.Fatal("mutated original configuration")
	}

	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()

	visited = nil

	report, _, failures = authenticateAll(ctx, cfg, func(ctx context.Context, name string) error { visited = append(visited, name); cancel(); return nil })
	if len(visited) != 1 || report.Results[1].Status != "canceled" || len(failures) == 0 {
		t.Fatal(report, failures)
	}
}

func TestLoginAllDoesNotReuseOneKeyForEveryService(t *testing.T) {
	testHome(t)
	t.Setenv("ALLOY_LOGIN_TOKEN_FILE", "shared-key")
	t.Setenv("ALLOY_LOGIN_TOKEN_FILE_GEMINI", "gemini-key")

	a := app{allLogin: true}
	if a.tokenFile("gemini") != "gemini-key" || a.tokenFile("anthropic") != "" {
		t.Fatal("batch login inherited a shared credential")
	}

	a.allLogin = false
	if a.tokenFile("anthropic") != "shared-key" {
		t.Fatal("single login changed")
	}
}

func TestEmptyLoginAllAndStaticOverview(t *testing.T) {
	testHome(t)
	command(t, "create", "--name", "teralith")

	var report loginReport
	if err := json.Unmarshal([]byte(command(t, "teralith", "login", "all", "--json")), &report); err != nil || !report.OK || len(report.Results) != 0 {
		t.Fatal(report, err)
	}

	for _, cmd := range [][]string{{"list"}, {"teralith"}, {"teralith", "--details"}} {
		text := command(t, cmd...)
		if !strings.Contains(text, "Providers") || !strings.Contains(text, "MCP connections") || !strings.Contains(text, "Harness profiles") {
			t.Fatal(text)
		}
	}
}

func TestOverviewProgressiveDisclosureAndRefresh(t *testing.T) {
	t.Setenv("NO_COLOR", "1")
	a := &app{root: filepath.Join(t.TempDir(), "missing")}
	m := newOverviewModel(a, t.Context(), "")
	views := []serverOverview{{serverView: serverView{Name: "teralith", Live: true}, Resources: resourceGroups{Providers: []resourceView{{Name: "openai"}}, HarnessProfiles: []resourceView{{Name: "secret-profile"}}}, Nodes: []listedNode{{Name: "worker", Registered: true, Process: "running", Processes: []nodeProcess{{PID: 123}}}}}}
	model, _ := m.Update(overviewMsg{views: views})

	m = model.(overviewModel)
	if strings.Contains(m.View().Content, "secret-profile") || strings.Contains(m.View().Content, "123") {
		t.Fatal("details visible before expanding")
	}

	group := slices.IndexFunc(m.rows, func(r overviewRow) bool { return r.category == "harness-profiles" })
	m.selected = group
	model, _ = m.Update(tea.KeyPressMsg{Code: tea.KeyEnter})

	m = model.(overviewModel)
	if !strings.Contains(m.View().Content, "secret-profile") {
		t.Fatal("expansion missing")
	}

	selected := m.rows[m.selected].key
	model, _ = m.Update(overviewMsg{views: views})

	m = model.(overviewModel)
	if m.rows[m.selected].key != selected || !m.expanded[selected] {
		t.Fatal("refresh lost navigation state")
	}

	model, _ = m.Update(tea.WindowSizeMsg{Width: 24, Height: 10})

	m = model.(overviewModel)
	for _, line := range strings.Split(m.View().Content, "\n") {
		if ansi.StringWidth(line) > 24 {
			t.Fatal("narrow layout overflow", line)
		}
	}

	model, cmd := m.Update(tea.KeyPressMsg{Text: "q", Code: 'q'})
	if model == nil || cmd == nil {
		t.Fatal("quit not handled")
	}
}
