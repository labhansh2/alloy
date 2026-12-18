package main

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"sync/atomic"
	"testing"

	"alloy/internal/localstate"
	"alloy/internal/serverdefinition"
)

func authorCommand(t *testing.T, args ...string) authorResult {
	t.Helper()

	var result authorResult
	if err := json.Unmarshal([]byte(command(t, append(args, "--json")...)), &result); err != nil || !result.OK {
		t.Fatal(result, err)
	}

	return result
}

func rejectAuthorCommand(t *testing.T, args ...string) {
	t.Helper()

	var out bytes.Buffer
	if err := Run(t.Context(), append(args, "--json"), nil, &out); err == nil {
		t.Fatalf("accepted invalid command: %v", args)
	}
}

func TestAuthorStoppedCRUDAndDependencies(t *testing.T) {
	root := testHome(t)
	command(t, "create", "--clean", "--name", "work")
	command(t, "work", "stop")

	cfg, err := readConfig(root, "work")
	if err != nil {
		t.Fatal(err)
	}

	cfg.Nodes = []nodeRegistration{{Name: "worker", Directory: t.TempDir()}}

	cfg.KnownAuth = []string{"historical"}
	if err := localstateWriteConfig(root, cfg); err != nil {
		t.Fatal(err)
	}

	statePath := filepath.Join(root, "work", "state.json")
	stateBefore, _ := os.ReadFile(statePath)

	result := authorCommand(t, "providers", "add", "openai", "--name", "personal")
	if !result.Saved || result.Applied || result.Restarted {
		t.Fatal("stopped server activated", result)
	}

	if duplicate := authorCommand(t, "work", "providers", "add", "openai", "--name", "personal"); !duplicate.Unchanged || duplicate.Saved {
		t.Fatal("duplicate add was not a no-op", duplicate)
	}

	authorCommand(t, "mcps", "add", "notion", "--endpoint", "https://mcp.notion.com/mcp")
	authorCommand(t, "auth-profiles", "add", "shared", "--auth", "api_key")
	authorCommand(t, "providers", "add", "google", "--name", "gemini", "--auth-profile", "shared")
	authorCommand(t, "http", "add", "public", "--endpoint", "https://example.com", "--auth", "none")
	authorCommand(t, "harness-profiles", "add", "research", "--harness", "codex", "--provider", "personal", "--mcp", "notion", "--model", "test-model")
	authorCommand(t, "harness-profiles", "update", "research", "--harness", "codex", "--disable-shell")

	cfg, err = readConfig(root, "work")
	if err != nil {
		t.Fatal(err)
	}

	resolved, err := cfg.Definition.Resolve()
	if err != nil || resolved.Resources["personal"].Auth.Driver != "api_key" || resolved.Resources["notion"].Auth.Mode != "mcp_native" || cfg.Definition.HarnessProfiles["research"].Codex.Model != "test-model" {
		t.Fatal("defaults or omitted settings lost", cfg.Definition, err)
	}

	definitionPath := filepath.Join(root, "work", "server.json")
	before, _ := os.ReadFile(definitionPath)

	for _, args := range [][]string{
		{"providers", "remove", "personal"},
		{"mcps", "remove", "notion"},
		{"auth-profiles", "remove", "shared"},
		{"http", "update", "public", "--endpoint", "http://external.example.com"},
		{"providers", "update", "personal", "--kind", "http"},
		{"http", "remove", "personal"},
		{"providers", "add", "openai", "--name", "personal", "--auth", "api_key", "--env", "TEST_KEY"},
		{"harness-profiles", "update", "research", "--api", "openai-responses"},
		{"auth-profiles", "update", "shared", "--endpoint", "https://example.com"},
	} {
		rejectAuthorCommand(t, args...)

		after, _ := os.ReadFile(definitionPath)
		if !bytes.Equal(before, after) {
			t.Fatalf("rejected edit changed definition: %v", args)
		}
	}

	authorCommand(t, "harness-profiles", "remove", "research")
	authorCommand(t, "mcps", "remove", "notion")
	authorCommand(t, "providers", "remove", "gemini")
	authorCommand(t, "auth-profiles", "remove", "shared")
	authorCommand(t, "resources", "update", "personal", "--auth", "api_key", "--env", "OPENAI_API_KEY")
	authorCommand(t, "resources", "update", "personal", "--auth", "api_key")

	cfg, err = readConfig(root, "work")
	if err != nil || cfg.Definition.Resources["personal"].Auth.Source != nil || cfg.Definition.Resources["personal"].Auth.Driver != "api_key" {
		t.Fatal("auth variant was merged rather than replaced", cfg, err)
	}

	stateAfter, _ := os.ReadFile(statePath)
	if !bytes.Equal(stateBefore, stateAfter) {
		t.Fatal("authoring changed private identity, node registration, or credential history")
	}

	if live, err := daemonRunning(t.Context(), root, "work"); err != nil || live {
		t.Fatal("authoring started stopped server", live, err)
	}
}

func TestAuthorPresetUpdatesPreserveSettings(t *testing.T) {
	root := testHome(t)
	command(t, "create", "--clean", "--name", "work")
	command(t, "work", "stop")
	authorCommand(t, "resources", "add", "personal", "--use", "alloy.openai", "--timeout", "30s")
	authorCommand(t, "resources", "update", "personal", "--use", "alloy.openai", "--max-request-bytes", "1024")
	authorCommand(t, "providers", "update", "personal", "--source", "managed")

	result := authorCommand(t, "providers", "update", "personal", "--timeout", "30s")
	if !result.Unchanged || result.Saved {
		t.Fatal("identical update rewrote definition", result)
	}

	cfg, err := readConfig(root, "work")
	if err != nil {
		t.Fatal(err)
	}

	r := cfg.Definition.Resources["personal"]
	if r.Use != "alloy.openai" || r.Limits.TimeoutSeconds != 30 || r.Limits.MaxRequestBytes != 1024 || r.Auth.Driver != "api_key" {
		t.Fatal("preset update lost omitted settings", r)
	}
}

func TestAuthorInspectionReadsLocalAvailabilityOnly(t *testing.T) {
	testHome(t)

	var requests atomic.Int64

	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests.Add(1)
		w.WriteHeader(http.StatusUnauthorized)
	}))
	defer upstream.Close()

	command(t, "create", "--clean", "--name", "work")
	command(t, "work", "stop")
	authorCommand(t, "providers", "add", "openai")
	authorCommand(t, "http", "add", "public", "--endpoint", upstream.URL, "--auth", "none")
	authorCommand(t, "mcps", "add", "native", "--endpoint", upstream.URL)
	authorCommand(t, "auth-profiles", "add", "unused", "--auth", "api_key")
	authorCommand(t, "harness-profiles", "add", "research", "--harness", "codex", "--provider", "openai", "--mcp", "native")

	for _, item := range []struct{ group, name, state string }{
		{"providers", "openai", "setup_required"},
		{"http", "public", "not_required"},
		{"mcps", "native", "unknown"},
		{"auth-profiles", "unused", "unbound"},
		{"harness-profiles", "research", "setup_required"},
	} {
		var view resourceView
		if err := json.Unmarshal([]byte(command(t, item.group, "inspect", item.name, "--json")), &view); err != nil || view.Auth != item.state {
			t.Fatal(item, view, err)
		}
	}

	command(t, "work", "--details")
	command(t, "resources", "--details")

	if requests.Load() != 0 {
		t.Fatal("authoring/inspection contacted upstream", requests.Load())
	}
}

func TestAuthorRunningApplicationAndPendingConflict(t *testing.T) {
	root := testHome(t)
	command(t, "create", "--clean", "--name", "work")

	before, _ := localstate.Read(root, "work")

	result := authorCommand(t, "providers", "add", "openai")
	if !result.Saved || !result.Applied || !result.Restarted {
		t.Fatal(result)
	}

	after, _ := localstate.Read(root, "work")
	if before.Token == after.Token {
		t.Fatal("running server did not restart")
	}

	var view resourceView
	if err := json.Unmarshal([]byte(command(t, "providers", "inspect", "openai", "--json")), &view); err != nil || view.Auth != "setup_required" {
		t.Fatal("authoring initiated authentication or inspection hid setup state", view, err)
	}

	if duplicate := authorCommand(t, "providers", "add", "openai"); !duplicate.Unchanged || duplicate.Restarted {
		t.Fatal(duplicate)
	}

	rejectAuthorCommand(t, "http", "add", "bad", "--endpoint", "http://external.example.com", "--auth", "none")

	unchanged, _ := localstate.Read(root, "work")
	if unchanged.Token != after.Token {
		t.Fatal("no-op or invalid edit restarted daemon")
	}

	cfg, err := readConfig(root, "work")
	if err != nil {
		t.Fatal(err)
	}

	cfg.Definition.Resources["manual"] = serverdefinition.Resource{Kind: "http", Endpoint: "https://example.com", Auth: &serverdefinition.Auth{Mode: "none"}}

	path := filepath.Join(root, "work", "server.json")
	if err := localstate.WriteJSON(path, cfg.Definition); err != nil {
		t.Fatal(err)
	}

	beforeBytes, _ := os.ReadFile(path)

	rejectAuthorCommand(t, "providers", "update", "openai", "--auth", "api_key")

	afterBytes, _ := os.ReadFile(path)
	if !bytes.Equal(beforeBytes, afterBytes) {
		t.Fatal("authoring overwrote pending manual definition")
	}

	command(t, "work", "apply")
	authorCommand(t, "http", "remove", "manual")

	cfg, err = readConfig(root, "work")
	if err != nil || !reflect.DeepEqual(cfg.KnownAuth, []string{"provider/openai"}) {
		t.Fatal("historical managed auth tracking lost", cfg.KnownAuth, err)
	}
}

func TestAuthorGlobalSelectionAndCatalog(t *testing.T) {
	root := testHome(t)

	var entries []capabilityView
	if err := json.Unmarshal([]byte(command(t, "catalog", "--json")), &entries); err != nil || len(entries) == 0 || entries[0].Configured != nil {
		t.Fatal("global support confused with configuration", entries, err)
	}

	rejectAuthorCommand(t, "providers", "add", "openai")

	if _, err := os.Stat(root); !os.IsNotExist(err) {
		t.Fatal("global authoring implicitly created server", err)
	}

	command(t, "create", "--clean", "--name", "one")
	command(t, "create", "--clean", "--name", "two")
	command(t, "one", "stop")
	command(t, "two", "stop")
	rejectAuthorCommand(t, "providers", "add", "openai")
	rejectAuthorCommand(t, "providers", "add", "openai", "--server", "one", "--server", "two")
	authorCommand(t, "providers", "add", "openai", "--server", "two")
	command(t, "services", "--server", "two", "--json")
	command(t, "login", "all", "--server", "one", "--json")
	authorCommand(t, "http", "add", "public", "--endpoint", "https://example.com", "--auth", "none", "--server", "one")
	command(t, "login", "public", "--server", "one", "--json")
	rejectAuthorCommand(t, "logout", "public", "--server", "one")

	one, _ := readConfig(root, "one")

	two, _ := readConfig(root, "two")
	if len(one.Resources) != 1 || one.Resources[0] != "public" || len(two.Resources) != 1 {
		t.Fatal("wrong server selected", one.Resources, two.Resources)
	}

	var groups resourceGroups
	if err := json.Unmarshal([]byte(command(t, "two", "resources", "--json")), &groups); err != nil || len(groups.Providers) != 1 {
		t.Fatal("configured capabilities not distinguished", groups, err)
	}

	found := false

	for _, entry := range groups.Supported {
		if entry.ID == "alloy.openai" {
			found = entry.Configured != nil && *entry.Configured
		}
	}

	if !found {
		t.Fatal("configured provider missing from catalog", groups.Supported)
	}

	if text := command(t, "two", "--details"); !strings.Contains(text, "setup_required") || !strings.Contains(text, "not configured") {
		t.Fatal("missing configuration/auth states", text)
	}
}

func TestAuthorArgumentConflicts(t *testing.T) {
	for _, args := range [][]string{
		{"add", "name", "--kind", "mcp"},
		{"add", "name", "--auth", "api_key", "--auth", "browser"},
		{"update", "name"},
		{"remove", "name", "--auth", "none"},
		{"add", "name", "--token", "secret"},
		{"add", "name", "--endpoint"},
		{"add", ".."},
	} {
		if _, err := parseAuthorArgs("providers", args); err == nil {
			t.Fatalf("accepted %v", args)
		}
	}
}

func TestAuthorProviderGatewayPreset(t *testing.T) {
	root := testHome(t)
	t.Setenv("ALLOY_TEST_ROUTER_KEY", "")

	command(t, "create", "--clean", "--name", "work")
	command(t, "work", "stop")
	authorCommand(t, "providers", "add", "openrouter", "--name", "router", "--env", "ALLOY_TEST_ROUTER_KEY")

	cfg, err := readConfig(root, "work")
	if err != nil {
		t.Fatal(err)
	}

	srv, err := compose(cfg)
	if err != nil {
		t.Fatal(err)
	}

	state, err := srv.AuthStatus(t.Context(), "provider/router")
	if err != nil || state.State != "setup_required" || state.Setup.Method != "api_key" ||
		state.Setup.URL != "https://openrouter.ai/keys" || state.Setup.Environment != "ALLOY_TEST_ROUTER_KEY" {
		t.Fatal(state, err)
	}

	found := false

	for _, entry := range supportedCapabilities(&cfg) {
		if entry.ID == "alloy.openrouter" && reflect.DeepEqual(entry.Instances, []string{"router"}) {
			found = true
		}
	}

	if !found {
		t.Fatal("configured provider preset was absent from the catalog")
	}

	rejectAuthorCommand(t, "providers", "update", "router", "--endpoint", "https://example.com")
}

func TestAuthorConcurrentRequests(t *testing.T) {
	root := testHome(t)
	command(t, "create", "--clean", "--name", "work")
	command(t, "work", "stop")
	authorCommand(t, "providers", "add", "openai", "--max-concurrent-requests", "7", "--timeout", "20s")
	authorCommand(t, "mcps", "add", "notes", "--endpoint", "https://example.com/mcp")
	authorCommand(t, "http", "add", "web", "--endpoint", "https://example.com", "--auth", "none")

	check := func(want int) {
		t.Helper()

		cfg, err := readConfig(root, "work")
		if err != nil {
			t.Fatal(err)
		}

		groups := resourceCatalog(cfg, true)
		for _, tc := range []struct {
			v     resourceView
			limit int
		}{{groups.Providers[0], want}, {groups.HTTP[0], 32}, {groups.MCPs[0], 64}} {
			if got := tc.v.Details["limits"].(map[string]any)["max_concurrent_requests"]; got != tc.limit {
				t.Fatalf("%s: got %v want %d", tc.v.Name, got, tc.limit)
			}
		}

		if cfg.Definition.Resources["openai"].Limits.TimeoutSeconds != 20 {
			t.Fatal("timeout lost")
		}
	}

	for _, v := range []string{"-1", "1025", "1.5", "999999999999999999999"} {
		rejectAuthorCommand(t, "providers", "update", "openai", "--max-concurrent-requests", v)
	}

	check(7)
	authorCommand(t, "providers", "update", "openai", "--max-concurrent-requests", "0")
	check(32)
}
