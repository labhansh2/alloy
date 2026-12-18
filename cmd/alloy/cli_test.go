package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"alloy/internal/localstate"
	"alloy/internal/serverdefinition"
	"alloy/node"

	"github.com/zalando/go-keyring"
)

var testBuildEnvironment map[string]string

func TestMain(m *testing.M) {
	if os.Getenv("ALLOY_CLI_TEST_DAEMON") == "1" && len(os.Args) == 3 && os.Args[1] == "_serve" {
		if err := Run(context.Background(), os.Args[1:], os.Stdin, os.Stdout); err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}

		os.Exit(0)
	}

	data, err := exec.Command("go", "env", "-json", "GOPATH", "GOCACHE").Output()
	if err != nil || json.Unmarshal(data, &testBuildEnvironment) != nil {
		fmt.Fprintln(os.Stderr, "cannot resolve isolated test build environment")
		os.Exit(1)
	}

	os.Exit(m.Run())
}

func testHome(t *testing.T) string {
	t.Helper()

	if err := supportedOS(); err != nil {
		t.Skip(err)
	}

	root := filepath.Join(t.TempDir(), ".alloy")
	for name, value := range testBuildEnvironment {
		t.Setenv(name, value)
	}

	t.Setenv("HOME", t.TempDir())
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	t.Setenv("ALLOY_HOME", root)
	t.Setenv("ALLOY_CLI_TEST_DAEMON", "1")
	t.Cleanup(func() {
		all, _ := configs(root)
		for _, cfg := range all {
			if err := stop(context.Background(), root, cfg.Name); err != nil {
				t.Error(err)
			}
		}
	})

	return root
}

func command(t *testing.T, args ...string) string {
	t.Helper()

	var out bytes.Buffer

	ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
	defer cancel()

	if err := Run(ctx, args, nil, &out); err != nil {
		t.Fatalf("%v: %v", args, err)
	}

	if slices.Contains(args, "--json") {
		var response struct {
			SchemaVersion int             `json:"schema_version"`
			Kind          string          `json:"kind"`
			Data          json.RawMessage `json:"data"`
		}
		if err := json.Unmarshal(out.Bytes(), &response); err != nil || response.SchemaVersion != 1 || response.Kind == "" || response.Data == nil {
			t.Fatalf("invalid CLI envelope: %s (%v)", out.String(), err)
		}

		return string(response.Data)
	}

	return out.String()
}

func configureTestResources(t *testing.T, root, name string, resources map[string]serverdefinition.Resource) config {
	t.Helper()

	cfg, err := readConfig(root, name)
	if err != nil {
		t.Fatal(err)
	}

	cfg.Definition.Resources = resources

	return configureTestDefinition(t, root, cfg.Definition)
}

func configureTestDefinition(t *testing.T, root string, d serverdefinition.Definition) config {
	t.Helper()

	path := filepath.Join(t.TempDir(), "definition.json")
	if err := localstate.WriteJSON(path, d); err != nil {
		t.Fatal(err)
	}

	command(t, d.Name, "configure", path)
	command(t, d.Name, "apply")

	cfg, err := readConfig(root, d.Name)
	if err != nil {
		t.Fatal(err)
	}

	return cfg
}

func keyResource(adapter string) serverdefinition.Resource {
	return serverdefinition.Resource{Kind: "provider", Adapter: adapter, Auth: &serverdefinition.Auth{Driver: "api_key"}}
}

func TestFirstUseLifecycleAndLocalNode(t *testing.T) {
	root := testHome(t)

	var all []serverView
	if err := json.Unmarshal([]byte(command(t, "--json")), &all); err != nil {
		t.Fatal(err)
	}

	if len(all) != 1 || !all[0].Live {
		t.Fatalf("servers = %+v", all)
	}

	name := all[0].Name

	binding, err := localstate.Read(root, name)
	if err != nil {
		t.Fatal(err)
	}

	if strings.Contains(command(t, "list", "--json"), binding.Token) {
		t.Fatal("token leaked in listing")
	}

	n, err := node.New(node.Config{Name: "test-node", ServerName: name})
	if err != nil {
		t.Fatal(err)
	}

	if _, err := n.Publish(t.Context(), "local.event.v1", "hello"); err != nil {
		t.Fatal(err)
	}

	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan error, 1)

	go func() { done <- n.Run(ctx) }()

	select {
	case <-n.Ready():
	case err := <-done:
		t.Fatal(err)
	case <-time.After(5 * time.Second):
		t.Fatal("node did not connect")
	}
	// Wait for the observed handshake to appear, not just client acknowledgement.
	var nodes string
	for deadline := time.Now().Add(time.Second); time.Now().Before(deadline); {
		nodes = command(t, name, "node", "list", "--json")
		if strings.Contains(nodes, "test-node") {
			break
		}

		time.Sleep(time.Millisecond)
	}

	if !strings.Contains(nodes, "test-node") {
		t.Error("live node not listed")
	}

	cancel()

	if err := <-done; err != nil {
		t.Fatal(err)
	}

	command(t, name, "stop")

	if got := command(t, "list"); !strings.Contains(got, "stopped") {
		t.Fatalf("stopped server restarted: %s", got)
	}

	if _, err := localstate.Read(root, name); err == nil {
		t.Fatal("stopped server remains discoverable")
	}

	if _, err := os.Stat(filepath.Join(root, name, "control.json")); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("stopped runtime binding retained")
	}

	command(t, name, "start")

	newBinding, err := localstate.Read(root, name)
	if err != nil || binding.Token == newBinding.Token {
		t.Fatal("restart did not refresh local authority")
	}

	command(t, "create", "--name", "custom-server")

	if got := command(t, "list", "--json"); !strings.Contains(got, "custom-server") {
		t.Fatal(got)
	}

	command(t, name, "start") // Idempotent; no duplicate daemon.
}

func TestInvalidCommandsAndHelpHaveNoServerSideEffects(t *testing.T) {
	root := testHome(t)
	command(t, "--help")

	if _, err := os.Stat(root); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("help created state")
	}

	if err := Run(t.Context(), []string{"nonsense"}, nil, &bytes.Buffer{}); err == nil {
		t.Fatal("unknown command accepted")
	}

	all, err := configs(root)
	if err != nil || len(all) != 0 {
		t.Fatalf("invalid command created a server: %v", err)
	}

	if err := Run(t.Context(), []string{"create", "--name", "../escape"}, nil, &bytes.Buffer{}); err == nil {
		t.Fatal("path traversal accepted")
	}
}

func TestFirstUseRepairsStaleProjectLocation(t *testing.T) {
	root := testHome(t)
	staleName := "stale-project-location"

	staleDirectory := filepath.Join(root, staleName)
	if err := os.MkdirAll(root, 0700); err != nil {
		t.Fatal(err)
	}

	if err := localstate.WriteJSON(filepath.Join(root, "locations.json"), map[string]string{staleName: staleDirectory}); err != nil {
		t.Fatal(err)
	}

	var output bytes.Buffer

	ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
	defer cancel()

	if err := Run(ctx, []string{"--json"}, nil, &output); err != nil {
		t.Fatal(err)
	}

	var (
		servers  []serverView
		response struct {
			Data []serverView `json:"data"`
		}
	)

	if err := json.Unmarshal(output.Bytes(), &response); err != nil {
		t.Fatal(err)
	}

	servers = response.Data

	if len(servers) != 1 || !servers[0].Live {
		t.Fatalf("first-use servers = %+v", servers)
	}

	locations, err := localstate.Locations(root)
	if err != nil {
		t.Fatal(err)
	}

	if _, exists := locations[staleName]; exists {
		t.Fatal("stale project location was retained")
	}

	if _, err := os.Stat(staleDirectory); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("repair unexpectedly created stale directory")
	}
}

func TestAPIKeyLoginLogoutAndNoSecretOutput(t *testing.T) {
	root := testHome(t)
	t.Setenv("HOME", t.TempDir())
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	keyring.MockInit()
	t.Cleanup(keyring.MockInit)
	command(t, "create", "--clean", "--name", "teralith")
	configureTestResources(t, root, "teralith", map[string]serverdefinition.Resource{"gemini": keyResource("google")})
	command(t, "teralith", "stop")
	keyPath := filepath.Join(t.TempDir(), "api-key")

	secret := "seeded-cli-secret"
	if err := os.WriteFile(keyPath, []byte(secret), 0600); err != nil {
		t.Fatal(err)
	}

	t.Setenv("ALLOY_LOGIN_TOKEN_FILE", keyPath)

	got := command(t, "teralith", "login", "gemini", "--json")
	if strings.Contains(got, secret) || !strings.Contains(got, "succeeded") {
		t.Fatal(got)
	}

	cfg, err := readConfig(root, "teralith")
	if err != nil {
		t.Fatal(err)
	}

	if cfg.Account == cfg.Name {
		t.Fatal("expected a private account distinct from the alias")
	}

	if _, err := localstate.BindStorage(t.Context(), "another", cfg.Account); err == nil {
		t.Fatal("CLI did not bind its account to the public alias")
	}

	srv, err := compose(cfg)
	if err != nil {
		t.Fatal(err)
	}

	if status, err := srv.AuthStatus(t.Context(), "provider/gemini"); err != nil || status.State != "ready" {
		t.Fatalf("saved key unavailable: %+v, %v", status, err)
	}

	command(t, "teralith", "logout", "gemini")

	if status, err := srv.AuthStatus(t.Context(), "provider/gemini"); err != nil || status.State != "setup_required" {
		t.Fatal("logout retained the API key")
	}

	if (&app{root: root}).view(t.Context(), "teralith").Live {
		t.Fatal("offline setup unexpectedly started daemon")
	}
}

func TestControlRejectsAnonymousAndBrowserRequests(t *testing.T) {
	root := testHome(t)
	command(t, "create", "--name", "teralith")

	binding, err := localstate.Read(root, "teralith")
	if err != nil {
		t.Fatal(err)
	}

	management, err := readControl(root, "teralith")
	if err != nil {
		t.Fatal(err)
	}

	files, err := os.ReadDir(filepath.Join(root, ".discovery"))
	if err != nil {
		t.Fatal(err)
	}

	for _, file := range files {
		data, err := os.ReadFile(filepath.Join(root, ".discovery", file.Name()))
		if err != nil || bytes.Contains(data, []byte(management.Token)) || bytes.Contains(data, []byte(management.URL)) {
			t.Fatal("control authority leaked into resource state")
		}
	}

	client := &http.Client{Timeout: time.Second, Transport: &http.Transport{Proxy: nil}}
	defer client.CloseIdleConnections()

	for _, variant := range []string{"anonymous", "wrong-token", "resource-token", "browser"} {
		req, err := http.NewRequestWithContext(t.Context(), "POST", management.URL+"/stop", nil)
		if err != nil {
			t.Fatal(err)
		}

		if variant == "wrong-token" {
			req.Header.Set("Authorization", "Bearer wrong-token")
		}

		if variant == "browser" {
			req.Header.Set("Authorization", "Bearer "+management.Token)
			req.Header.Set("Origin", "https://evil.example")
		}

		if variant == "resource-token" {
			req.Header.Set("Authorization", "Bearer "+binding.Token)
		}

		resp, err := client.Do(req)
		if err != nil {
			t.Fatal(err)
		}

		_ = resp.Body.Close()
		if resp.StatusCode != http.StatusUnauthorized {
			t.Errorf("%s: status %d", variant, resp.StatusCode)
		}
	}

	if !strings.Contains(command(t, "teralith", "status"), "live") {
		t.Fatal("unauthorized request stopped daemon")
	}
}
