package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"alloy/credentials"
	"alloy/internal/localstate"
	"alloy/internal/serverdefinition"
	"alloy/node"
	"alloy/server"
	"alloy/service"
	"github.com/zalando/go-keyring"
)

func inProcessDaemon(t *testing.T, root string, d serverdefinition.Definition) config {
	t.Helper()

	dir := filepath.Join(root, d.Name)
	if err := privateDirectory(dir); err != nil {
		t.Fatal(err)
	}

	for name, value := range map[string]any{"server.json": d, "launch.json": d, "state.json": privateConfig{Version: 1, Name: d.Name, Account: "in-process-" + d.Name}} {
		if err := localstate.WriteJSON(filepath.Join(dir, name), value); err != nil {
			t.Fatal(err)
		}
	}

	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)

	go func() { done <- serve(ctx, root, d.Name) }()

	t.Cleanup(func() {
		cancel()

		select {
		case err := <-done:
			if err != nil {
				t.Error(err)
			}
		case <-time.After(10 * time.Second):
			t.Error("daemon failed to stop")
		}
	})

	deadline := time.Now().Add(5 * time.Second)
	for control(t.Context(), root, d.Name, "GET", "/status", nil) != nil {
		if time.Now().After(deadline) {
			t.Fatal("in-process daemon did not start")
		}

		time.Sleep(10 * time.Millisecond)
	}

	cfg, err := readConfig(root, d.Name)
	if err != nil {
		t.Fatal(err)
	}

	return cfg
}

func TestLiveDeclarativeSetupDoesNotRestartOrChangeDefinition(t *testing.T) {
	root := testHome(t)
	t.Setenv("HOME", t.TempDir())
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	keyring.MockInit()
	t.Cleanup(keyring.MockInit)

	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/public" {
			w.WriteHeader(http.StatusOK)
			return
		}

		if r.Header.Get("Authorization") != "Bearer test-managed-secret" {
			t.Error("missing server-owned key")
		}

		w.WriteHeader(http.StatusOK)
	}))
	defer upstream.Close()

	d := serverdefinition.Definition{SchemaVersion: 1, Name: "live", Access: serverdefinition.Access{Mode: "same_user"},
		Auth: map[string]serverdefinition.Auth{"account": {Driver: "api_key", Apply: &serverdefinition.Application{Type: "header", Name: "Authorization"}}},
		Resources: map[string]serverdefinition.Resource{
			"key":    {Kind: "http", Endpoint: upstream.URL, Auth: &serverdefinition.Auth{Profile: "account"}, Verify: &service.Verification{Path: "check"}},
			"key2":   {Kind: "http", Endpoint: upstream.URL + "/other", Auth: &serverdefinition.Auth{Profile: "account"}},
			"public": {Kind: "http", Endpoint: upstream.URL, Auth: &serverdefinition.Auth{Mode: "none"}},
		}}
	cfg := inProcessDaemon(t, root, d)
	before, _ := localstate.Read(root, "live")

	n, err := node.New(node.Config{Name: "consumer", ServerName: "live"})
	if err != nil {
		t.Fatal(err)
	}

	key, err := n.HTTP(t.Context(), "key")
	if err != nil {
		t.Fatal(err)
	}

	public, err := n.HTTP(t.Context(), "public")
	if err != nil {
		t.Fatal(err)
	}

	request := func(connectionURL string, client *http.Client) int {
		t.Helper()
		r, _ := http.NewRequestWithContext(t.Context(), "GET", connectionURL, nil)

		response, err := client.Do(r)
		if err != nil {
			t.Fatal(err)
		}

		response.Body.Close()

		return response.StatusCode
	}
	if request(key.BaseURL()+"data", key.HTTPClient()) != http.StatusBadGateway {
		t.Fatal("missing credentials forwarded")
	}

	if request(public.BaseURL()+"public", public.HTTPClient()) != http.StatusOK {
		t.Fatal("unrelated capability unavailable")
	}

	path := filepath.Join(t.TempDir(), "key")
	if err := os.WriteFile(path, []byte("test-managed-secret"), 0600); err != nil {
		t.Fatal(err)
	}

	t.Setenv("ALLOY_LOGIN_TOKEN_FILE_KEY", path)
	t.Setenv("ALLOY_LOGIN_TOKEN_FILE_KEY2", "")

	var report loginReport
	if err := json.Unmarshal([]byte(command(t, "live", "login", "all", "--json")), &report); err != nil || !report.OK {
		t.Fatal(report, err)
	}

	if len(report.Results) != 3 || report.Results[1].Status != "shared" {
		t.Fatal("shared profile setup not deduplicated", report)
	}

	if request(key.BaseURL()+"data", key.HTTPClient()) != http.StatusOK {
		t.Fatal("saved authority not available to existing connection")
	}

	var verification service.VerificationResult
	if err := json.Unmarshal([]byte(command(t, "verify", "key", "--server", "live", "--json")), &verification); err != nil || verification.State != "verified" {
		t.Fatal(verification, err)
	}

	after, _ := localstate.Read(root, "live")
	if before.Token != after.Token || before.Generation != after.Generation || before.URL != after.URL {
		t.Fatal("login restarted the daemon")
	}

	management, err := readControl(root, "live")
	if err != nil || before.Token == management.Token {
		t.Fatal("resource and management authority are not separate")
	}

	updated, err := readConfig(root, "live")
	if err != nil || definitionRevision(updated.Definition) != definitionRevision(cfg.Definition) {
		t.Fatal("login modified declaration", err)
	}

	command(t, "live", "logout", "key")

	if request(key.BaseURL()+"data", key.HTTPClient()) != http.StatusBadGateway {
		t.Fatal("logout retained authority")
	}

	if request(public.BaseURL()+"public", public.HTTPClient()) != http.StatusOK {
		t.Fatal("logout disrupted unrelated capability")
	}

	after, _ = localstate.Read(root, "live")
	if before.Token != after.Token {
		t.Fatal("logout restarted daemon")
	}
}

func TestConfigurationValidationAndPinnedApplication(t *testing.T) {
	root := testHome(t)
	command(t, "create", "--clean", "--name", "teralith")

	dir := filepath.Join(root, "teralith")
	before, _ := localstate.Read(root, "teralith")

	cfg, err := readConfig(root, "teralith")
	if err != nil {
		t.Fatal(err)
	}

	invalid := filepath.Join(t.TempDir(), "invalid.json")
	if err := os.WriteFile(invalid, []byte(`{"schema_version":2}`), 0600); err != nil {
		t.Fatal(err)
	}

	var out bytes.Buffer
	if err := Run(t.Context(), []string{"teralith", "configure", invalid}, nil, &out); err == nil {
		t.Fatal("invalid candidate saved")
	}

	after, _ := localstate.Read(root, "teralith")
	if before.Token != after.Token {
		t.Fatal("invalid edit stopped working daemon")
	}

	valid, _ := json.Marshal(cfg.Definition)

	if err := os.WriteFile(filepath.Join(dir, "server.json"), []byte(`{"schema_version":999}`), 0600); err != nil {
		t.Fatal(err)
	}

	out.Reset()

	if err := Run(t.Context(), []string{"teralith", "apply"}, nil, &out); err == nil {
		t.Fatal("invalid edit applied")
	}

	var status serverView
	if err := json.Unmarshal([]byte(command(t, "teralith", "status", "--json")), &status); err != nil || !status.Live || !status.DefinitionInvalid {
		t.Fatal(status, err)
	}

	after, _ = localstate.Read(root, "teralith")
	if before.Token != after.Token {
		t.Fatal("invalid apply replaced running revision")
	}

	command(t, "teralith", "stop")

	if err := os.WriteFile(filepath.Join(dir, "server.json"), valid, 0600); err != nil {
		t.Fatal(err)
	}
	// The child uses launch.json, not a source file that can change after
	// validation. Test this directly without starting a second subprocess.
	cfg.Definition.Resources["openai"] = serverdefinition.Resource{Use: "alloy.openai"}
	if err := localstate.WriteJSON(filepath.Join(dir, "launch.json"), cfg.Definition); err != nil {
		t.Fatal(err)
	}

	pinned, err := readConfigFile(root, "teralith", "launch.json")
	if err != nil || len(pinned.Resources) != 1 {
		t.Fatal("candidate not pinned", err)
	}

	authored, err := readConfig(root, "teralith")
	if err != nil || len(authored.Resources) != 0 {
		t.Fatal("snapshot changed authored definition", err)
	}

	command(t, "teralith", "apply")

	after, _ = localstate.Read(root, "teralith")
	if before.Token == after.Token {
		t.Fatal("apply did not restart")
	}
}

func TestOldConfigurationRejectedWithoutReinterpretation(t *testing.T) {
	root := testHome(t)

	dir := filepath.Join(root, "old")
	if err := privateDirectory(dir); err != nil {
		t.Fatal(err)
	}

	data := []byte(`{"name":"old","account":"keep","resources":["openai"]}`)
	if err := os.WriteFile(filepath.Join(dir, "server.json"), data, 0600); err != nil {
		t.Fatal(err)
	}

	if _, err := readConfig(root, "old"); err == nil || !strings.Contains(err.Error(), "recreate") {
		t.Fatal("legacy config accepted", err)
	}

	current, _ := os.ReadFile(filepath.Join(dir, "server.json"))
	if !bytes.Equal(current, data) {
		t.Fatal("old file rewritten")
	}
}

type compositionStore struct {
	mu    sync.Mutex
	data  []byte
	reads int
}

func (s *compositionStore) WithRecord(ctx context.Context, work func(credentials.Record) error) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	if err := ctx.Err(); err != nil {
		return err
	}

	return work(s)
}
func (s *compositionStore) Load() ([]byte, error) {
	s.reads++
	if s.data == nil {
		return nil, os.ErrNotExist
	}

	return append([]byte(nil), s.data...), nil
}
func (s *compositionStore) Save(data []byte) error { s.data = append([]byte(nil), data...); return nil }

func TestComposeFixturesWithoutCredentialOrNetworkAccess(t *testing.T) {
	paths, _ := filepath.Glob("../../internal/serverdefinition/testdata/*.json")
	for _, path := range paths {
		t.Run(filepath.Base(path), func(t *testing.T) {
			t.Setenv("HOME", t.TempDir())
			t.Setenv("XDG_CONFIG_HOME", t.TempDir())

			file, err := os.Open(path)
			if err != nil {
				t.Fatal(err)
			}
			defer file.Close()

			d, err := serverdefinition.Decode(file)
			if err != nil {
				t.Fatal(err)
			}

			store := &compositionStore{}
			options := []server.Option{}

			resolved, _ := d.Resolve()
			for name := range resolved.Auth {
				options = append(options, server.WithCredentialStore(name, store))
			}

			for name, r := range resolved.Resources {
				options = append(options, server.WithCredentialStore(r.Kind+"/"+name, store))
			}

			if _, err := composeWithOptions(configFromDefinition(d, "composition-test"), options); err != nil {
				t.Fatal(err)
			}

			if store.reads != 0 {
				t.Fatal("composition accessed credentials")
			}
		})
	}
}

func TestSetupSessionCancellationAndRevisionGuard(t *testing.T) {
	root := testHome(t)
	t.Setenv("HOME", t.TempDir())
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	keyring.MockInit()
	t.Cleanup(keyring.MockInit)

	d := serverdefinition.Definition{SchemaVersion: 1, Name: "setup", Access: serverdefinition.Access{Mode: "same_user"}, Resources: map[string]serverdefinition.Resource{"key": keyResource("google")}}
	cfg := inProcessDaemon(t, root, d)

	var started struct {
		ID string `json:"id"`
	}
	if err := controlValue(t.Context(), root, "setup", "POST", "/auth/setup", setupSelection{Selection: "provider/key", Revision: "wrong"}, &started); err == nil {
		t.Fatal("wrong revision accepted")
	}

	if err := controlValue(t.Context(), root, "setup", "POST", "/auth/setup", setupSelection{Selection: "provider/key", Revision: definitionRevision(cfg.Definition)}, &started); err != nil {
		t.Fatal(err)
	}

	var event setupEvent
	for deadline := time.Now().Add(3 * time.Second); time.Now().Before(deadline); {
		if err := control(t.Context(), root, "setup", "GET", "/auth/setup/"+started.ID, &event); err != nil {
			t.Fatal(err)
		}

		if event.Type == "secret" {
			break
		}

		time.Sleep(10 * time.Millisecond)
	}

	if event.Type != "secret" {
		t.Fatal(event)
	}

	if err := controlValue(t.Context(), root, "setup", "POST", "/auth/setup/"+started.ID, setupReply{ID: "wrong", Value: "must-not-save"}, nil); err == nil {
		t.Fatal("wrong prompt reply accepted")
	}

	if err := controlValue(t.Context(), root, "setup", "DELETE", "/auth/setup/"+started.ID, nil, nil); err != nil {
		t.Fatal(err)
	}
	// Wait until the cancelled worker has released the credential owner lock.
	for deadline := time.Now().Add(3 * time.Second); time.Now().Before(deadline); {
		states, err := authStates(t.Context(), root, cfg)
		if err == nil && states["key"].State == "setup_required" {
			return
		}

		time.Sleep(10 * time.Millisecond)
	}

	t.Fatal("cancelled setup retained credentials or blocked management")
}

// Keep the body of an administrative response out of diagnostics, even if a
// compromised local service returns credential-looking content in its errors.
func TestManagementResponseErrorsAreSanitized(t *testing.T) {
	root := testHome(t)

	dir := filepath.Join(root, "error")
	if err := privateDirectory(dir); err != nil {
		t.Fatal(err)
	}

	remote := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusInternalServerError)
		io.WriteString(w, "Bearer private-secret")
	}))
	defer remote.Close()

	r, err := localstate.Reserve(root, "error")
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()

	if err := r.Publish("http://127.0.0.1:1", strings.Repeat("a", 32)); err != nil {
		t.Fatal(err)
	}

	if err := localstate.WriteJSON(filepath.Join(dir, "control.json"), localstate.Binding{Version: 1, Generation: r.Generation(), URL: remote.URL, Token: strings.Repeat("b", 32)}); err != nil {
		t.Fatal(err)
	}

	err = control(t.Context(), root, "error", "GET", "/status", nil)
	if err == nil || strings.Contains(err.Error(), "private-secret") {
		t.Fatal("unsafe management error", err)
	}
}

func TestCustomProviderBrowserSetupAndNativeRequests(t *testing.T) {
	root := testHome(t)
	t.Setenv("HOME", t.TempDir())
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	keyring.MockInit()
	t.Cleanup(keyring.MockInit)

	callback, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}

	redirect := "http://" + callback.Addr().String() + "/callback"
	_ = callback.Close()

	var exchanges, requests atomic.Int32

	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/authorize":
			q := r.URL.Query()
			if q.Get("redirect_uri") != redirect || q.Get("code_challenge_method") != "S256" {
				t.Error("browser setup did not carry the registered redirect or PKCE")
			}

			http.Redirect(w, r, redirect+"?"+url.Values{"state": {q.Get("state")}, "code": {"local-code"}}.Encode(), http.StatusFound)
		case "/token":
			exchanges.Add(1)

			if err := r.ParseForm(); err != nil || r.Form.Get("client_id") != "native-client" || r.Form.Get("code") != "local-code" || r.Form.Get("code_verifier") == "" {
				t.Error("invalid exchange form", err)
			}

			w.Header().Set("Content-Type", "application/json")
			_, _ = io.WriteString(w, `{"access_token":"upstream-only","token_type":"Bearer","expires_in":3600}`)
		case "/native/v1/chat/completions":
			requests.Add(1)

			body, _ := io.ReadAll(r.Body)
			if r.Header.Get("Authorization") != "Bearer upstream-only" || r.Header.Get("X-OpenCode-Session") != "test-session" || string(body) != `{"model":"native-model"}` {
				t.Error("native request or upstream credential was changed")
			}

			w.Header().Set("Content-Type", "text/event-stream")
			_, _ = io.WriteString(w, "data: native stream\n\n")
		default:
			http.NotFound(w, r)
		}
	}))
	defer upstream.Close()

	command(t, "create", "--clean", "--name", "native")
	command(t, "native", "stop")
	authorCommand(t, "providers", "add", "inference", "--endpoint", upstream.URL+"/native/v1", "--auth", "oauth",
		"--authorization-url", upstream.URL+"/authorize", "--token-url", upstream.URL+"/token", "--client-id", "native-client",
		"--redirect-url", redirect, "--timeout", "15s", "--max-request-bytes", "128")

	authored, err := readConfig(root, "native")
	if err != nil {
		t.Fatal(err)
	}

	cfg := inProcessDaemon(t, root, authored.Definition)

	consumer, err := node.New(node.Config{Name: "consumer", ServerName: "native"})
	if err != nil {
		t.Fatal(err)
	}

	connection, err := consumer.Provider(t.Context(), "inference")
	if err != nil {
		t.Fatal(err)
	}

	request := func() (int, string) {
		t.Helper()

		r, _ := http.NewRequestWithContext(t.Context(), "POST", connection.BaseURL()+"chat/completions", strings.NewReader(`{"model":"native-model"}`))
		r.Header.Set("Authorization", "Bearer "+connection.Token())
		r.Header.Set("X-OpenCode-Session", "test-session")

		response, err := connection.HTTPClient().Do(r)
		if err != nil {
			t.Fatal(err)
		}
		defer response.Body.Close()

		data, err := io.ReadAll(response.Body)
		if err != nil {
			t.Fatal(err)
		}

		return response.StatusCode, string(data)
	}

	if status, _ := request(); status != http.StatusBadGateway || exchanges.Load() != 0 || requests.Load() != 0 {
		t.Fatal("startup or an unauthenticated inference request contacted upstream", status)
	}

	assertState := func(want string) {
		t.Helper()

		states, err := authStates(t.Context(), root, cfg)
		if err != nil || states["inference"].State != want {
			t.Fatalf("auth status = %v, %v; want %s", states, err, want)
		}
	}
	assertState("setup_required")

	a := &app{root: root}

	open := func(ctx context.Context, link string) error {
		r, err := http.NewRequestWithContext(ctx, "GET", link, nil)
		if err != nil {
			return err
		}

		response, err := upstream.Client().Do(r)
		if err != nil {
			return err
		}
		defer response.Body.Close()

		if response.StatusCode != http.StatusOK {
			return errors.New("authorization callback failed")
		}

		return nil
	}
	if err := a.remoteSetup(t.Context(), cfg, "provider/inference", service.LoginOptions{OpenBrowser: open}); err != nil {
		t.Fatal(err)
	}

	assertState("ready")

	if status, body := request(); status != http.StatusOK || body != "data: native stream\n\n" {
		t.Fatal("provider response failed", status, body)
	}

	canceled := errors.New("browser canceled")

	err = a.remoteSetup(t.Context(), cfg, "provider/inference", service.LoginOptions{Replace: true, OpenBrowser: func(ctx context.Context, link string) error {
		if err := open(ctx, link); err != nil {
			return err
		}

		return canceled
	}})
	if !errors.Is(err, canceled) || exchanges.Load() != 1 {
		t.Fatal("canceled browser setup triggered an exchange", err)
	}

	assertState("ready")
}

func TestSharedProfileIndependentGatewayCapacity(t *testing.T) {
	root := testHome(t)
	t.Setenv("ALLOY_TEST_CAPACITY_KEY", "test-key")

	var calls atomic.Int32

	up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer test-key" {
			t.Error("shared auth missing")
		}

		calls.Add(1)
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = io.WriteString(w, "data: ready\n\n")
		w.(http.Flusher).Flush()
		<-r.Context().Done()
	}))
	t.Cleanup(up.Close)
	// Keep downstream clients connected until daemon cleanup cancels the upstreams.
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	t.Cleanup(cancel)

	var streams []io.ReadCloser

	t.Cleanup(func() {
		for _, body := range streams {
			_, _ = io.Copy(io.Discard, body)
			_ = body.Close()
		}

		if ctx.Err() != nil {
			t.Error("streams outlived daemon shutdown")
		}
	})

	d := serverdefinition.Definition{SchemaVersion: 1, Name: "capacity", Access: serverdefinition.Access{Mode: "same_user"},
		Auth: map[string]serverdefinition.Auth{"shared": {
			Driver: "api_key",
			Source: &serverdefinition.Source{Type: "environment", Env: "ALLOY_TEST_CAPACITY_KEY"},
			Apply:  &serverdefinition.Application{Type: "header", Name: "Authorization"},
		}},
		Resources: map[string]serverdefinition.Resource{}}
	for _, kind := range []string{"http", "provider", "mcp"} {
		d.Resources[kind] = serverdefinition.Resource{
			Kind: kind, Endpoint: up.URL, Auth: &serverdefinition.Auth{Profile: "shared"},
			Limits: &serverdefinition.Limits{MaxConcurrentRequests: 1},
		}
	}

	inProcessDaemon(t, root, d)

	n, err := node.New(node.Config{Name: "consumer", ServerName: d.Name})
	if err != nil {
		t.Fatal(err)
	}

	h, err := n.HTTP(t.Context(), "http")
	if err != nil {
		t.Fatal(err)
	}

	p, err := n.Provider(t.Context(), "provider")
	if err != nil {
		t.Fatal(err)
	}

	m, err := n.MCP(t.Context(), "mcp")
	if err != nil {
		t.Fatal(err)
	}

	for _, target := range []struct {
		url    string
		client *http.Client
	}{{h.BaseURL(), h.HTTPClient()}, {p.BaseURL(), p.HTTPClient()}, {m.URL(), m.HTTPClient()}} {
		for _, want := range []int{200, 503} {
			req, _ := http.NewRequestWithContext(ctx, "GET", target.url, nil)
			if target.url == p.BaseURL() {
				req.Header.Set("Authorization", "Bearer "+p.Token())
			}

			res, err := target.client.Do(req)
			if err != nil {
				t.Fatal(err)
			}

			streams = append(streams, res.Body)
			if res.StatusCode != want {
				t.Fatalf("%s: got %d want %d", target.url, res.StatusCode, want)
			}

			if want == 200 {
				if _, err := io.ReadFull(res.Body, make([]byte, 1)); err != nil {
					t.Fatal(err)
				}
			}
		}
	}

	if calls.Load() != 3 {
		t.Fatalf("upstream calls = %d", calls.Load())
	}
}

func TestResourceOnlyPublicationCannotBeControlled(t *testing.T) {
	root := testHome(t)
	command(t, "create", "--name", "work")

	old, err := readControl(root, "work")
	if err != nil {
		t.Fatal(err)
	}

	newEmbedded := func() *server.Server {
		return server.New(server.WithName("work"), server.WithAccess(server.SameUser()))
	}

	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()

	if err := newEmbedded().Run(ctx); err == nil || !strings.Contains(err.Error(), "already reserved") {
		t.Fatal("embedded server did not respect a live CLI publisher:", err)
	}

	command(t, "work", "stop")

	var hits atomic.Int32

	trap := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { hits.Add(1) }))
	defer trap.Close()

	old.URL = trap.URL

	dir := filepath.Join(root, "work")
	if err := localstate.WriteJSON(filepath.Join(dir, "control.json"), old); err != nil {
		t.Fatal(err)
	}

	legacy := map[string]string{"url": trap.URL, "token": old.Token, "control_url": trap.URL, "control_token": old.Token}
	if err := localstate.WriteJSON(filepath.Join(dir, "runtime.json"), legacy); err != nil {
		t.Fatal(err)
	}

	if _, err := localstate.Read(root, "work"); err == nil {
		t.Fatal("read legacy mixed binding")
	}

	embedded := newEmbedded()

	embeddedCtx, stopEmbedded := context.WithCancel(t.Context())
	defer stopEmbedded()

	done := make(chan error, 1)

	go func() { done <- embedded.Run(embeddedCtx) }()

	select {
	case <-embedded.Ready():
	case err := <-done:
		t.Fatal("failed to start embedded server:", err)
	case <-time.After(5 * time.Second):
		t.Fatal("embedded server did not become ready")
	}

	t.Cleanup(func() {
		stopEmbedded()

		select {
		case err := <-done:
			if err != nil {
				t.Error(err)
			}
		case <-time.After(7 * time.Second):
			t.Error("embedded server did not stop")
		}
	})

	worker, err := node.New(node.Config{Name: "worker", ServerName: "work"})
	if err != nil {
		t.Fatal(err)
	}

	if err := control(t.Context(), root, "work", "POST", "/stop", nil); err == nil {
		t.Fatal("controlled a resource-only server")
	}

	if err := start(t.Context(), root, "work"); err == nil {
		t.Fatal("daemon stole a live name")
	}

	if err := stop(t.Context(), root, "work"); err != nil {
		t.Fatal(err)
	}

	command(t, "work", "delete", "--yes")

	if b, err := localstate.Read(root, "work"); err != nil || b.Generation != embedded.LocalGeneration() || hits.Load() != 0 {
		t.Fatal("CLI contacted stale control or withdrew another publisher")
	}

	if _, err := worker.Publish(t.Context(), "jobs", nil); err != nil {
		t.Fatal("embedded server unavailable after CLI operations:", err)
	}
}
