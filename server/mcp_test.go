package server

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"alloy/mcp"
	"alloy/provider"
	"alloy/service"
)

func TestMCPRegistrationAndAuthorization(t *testing.T) {
	srv := New()

	config := mcp.Config{URL: "https://example.com/mcp", Auth: service.NoAuth{}}
	for _, name := range []string{"", ".", "..", "bad/name"} {
		if err := srv.AddMCP(name, config); err == nil {
			t.Errorf("invalid name accepted: %q", name)
		}
	}

	if err := srv.AddMCP("notes", config); err != nil {
		t.Fatal(err)
	}

	if err := srv.AddMCP("notes", config); err == nil {
		t.Fatal("duplicate MCP accepted")
	}

	if err := srv.AddClient("bad", Client{Token: strings.Repeat("b", 32), MCP: []string{"missing"}}); err == nil {
		t.Fatal("unregistered grant accepted")
	}

	client := Client{Token: strings.Repeat("a", 32), MCP: []string{"notes"}}
	if err := srv.AddClient("app", client); err != nil {
		t.Fatal(err)
	}

	client.MCP[0] = "changed"

	check := func(token, origin string, want int) {
		t.Helper()

		r := httptest.NewRequest("GET", "/v1/mcp/notes", nil)
		r.SetPathValue("mcp", "notes")

		if token != "" {
			r.Header.Set("Authorization", "Bearer "+token)
		}

		if origin != "" {
			r.Header.Set("Origin", origin)
		}

		w := httptest.NewRecorder()
		srv.mcpHandler(w, r)

		if w.Code != want {
			t.Fatalf("got HTTP %d, want %d", w.Code, want)
		}
	}
	check(client.Token, "", 204)
	check("", "", 401)
	check(client.Token, "https://example.com", 403)

	if err := srv.AddClient("no-grants", Client{Token: strings.Repeat("c", 32)}); err != nil {
		t.Fatal(err)
	}

	check(strings.Repeat("c", 32), "", 403)

	srv.mu.Lock()

	for digest, binding := range srv.clients {
		if binding.name == "app" {
			binding.expiresAt = time.Now().Add(-time.Second)
			srv.clients[digest] = binding
		}
	}

	srv.mu.Unlock()
	check(client.Token, "", 401)

	ctx, cancel := context.WithCancel(context.Background())
	cancel()

	if err := srv.Run(ctx); err != nil {
		t.Fatal(err)
	}

	if err := srv.AddMCP("late", config); err == nil {
		t.Fatal("registration after Run accepted")
	}
}

func TestLoginIncludesMCPAndCollectsSetupFailures(t *testing.T) {
	srv := New()

	var logins []string

	mcpAuth := registerTestDriver(t, srv, callbackDriver{
		auth: func(*http.Request) error { return nil },
		login: func(_ context.Context, options service.LoginOptions) error {
			logins = append(logins, "mcp")

			if err := srv.AddMCP("during-login", mcp.Config{}); err == nil {
				t.Error("registration during login accepted")
			}

			return errors.New("notes login failed")
		},
	})
	if err := srv.AddMCP("notes", mcp.Config{URL: "https://example.com/mcp", Auth: mcpAuth}); err != nil {
		t.Fatal(err)
	}

	WithAuthDriver("models", func(service.DriverConfig) (service.Driver, error) {
		return callbackDriver{
			auth: func(*http.Request) error { return nil },
			login: func(context.Context, service.LoginOptions) error {
				logins = append(logins, "provider")
				return errors.New("models login failed")
			},
		}, nil
	})(srv)

	if err := srv.AddProvider("models", provider.Config{HTTP: service.HTTP{BaseURL: "https://example.com/v1", Auth: service.Custom{Driver: "models"}}}); err != nil {
		t.Fatal(err)
	}

	if err := srv.LoginAuth(context.Background(), service.LoginOptions{}); !errors.Is(err, service.ErrUnavailable) || !strings.Contains(err.Error(), "mcp/notes") || !strings.Contains(err.Error(), "provider/models") || strings.Contains(err.Error(), "login failed") {
		t.Fatalf("login hid setup failures: %v", err)
	}

	if strings.Join(logins, ",") != "mcp,provider" {
		t.Fatalf("login sequence: %v", logins)
	}

	if srv.Addr() != "" {
		t.Fatal("login started the server")
	}

	if err := srv.AddClient("after-login", Client{Token: strings.Repeat("a", 32)}); err != nil {
		t.Fatal("login did not release setup guard")
	}
}

func TestMCPStartupDoesNotAuthenticate(t *testing.T) {
	srv := New()

	auth := registerTestDriver(t, srv, callbackDriver{auth: func(*http.Request) error { t.Error("startup made an upstream request"); return nil }})
	if err := srv.AddMCP("notes", mcp.Config{
		URL: "https://example.com/mcp", Auth: auth,
	}); err != nil {
		t.Fatal(err)
	}

	runEventServer(t, srv)
}

func TestMCPLoginWithoutInteractiveFlowReportsKeyRequirements(t *testing.T) {
	srv := New()

	t.Setenv("REMOTE_MCP_TOKEN", "")

	if err := srv.AddMCP("remote", mcp.Config{
		URL: "https://example.com/mcp", Auth: service.APIKey{Header: "Authorization", Source: service.Environment("REMOTE_MCP_TOKEN"), SetupURL: "https://example.com/settings/tokens"},
	}); err != nil {
		t.Fatal(err)
	}

	err := srv.LoginAuth(context.Background(), service.LoginOptions{})
	if !errors.Is(err, service.ErrSetupRequired) || !strings.Contains(err.Error(), "mcp/remote") {
		t.Fatalf("missing key guidance: %v", err)
	}

	status, err := srv.AuthStatus(t.Context(), "mcp/remote")
	if err != nil || status.Setup.Environment != "REMOTE_MCP_TOKEN" {
		t.Fatal(status, err)
	}
}

type observingDriver struct {
	callbackDriver
	observed atomic.Int32
}

func (d *observingDriver) ObserveResponse(ctx context.Context, status int, challenges []string) error {
	if _, ok := ctx.Deadline(); !ok || status != 200 || strings.Join(challenges, ",") != "synthetic-one,synthetic-two" {
		return errors.New("missing observer metadata")
	}

	if d.observed.Add(1) == 1 {
		return errors.New("synthetic-secret")
	}

	return nil
}

func TestMCPDriverObservationBeforeSessionCommit(t *testing.T) {
	var calls atomic.Int32

	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)

		body, err := io.ReadAll(r.Body)
		if err != nil || string(body) != "message" || len(r.Trailer) != 0 {
			t.Error("changed MCP upload")
		}

		w.Header().Add("WWW-Authenticate", "synthetic-one")
		w.Header().Add("WWW-Authenticate", "synthetic-two")
		w.Header().Set("Mcp-Session-Id", "synthetic-session")
		_, _ = w.Write([]byte("result"))
	}))
	defer upstream.Close()

	driver := &observingDriver{callbackDriver: callbackDriver{auth: func(r *http.Request) error {
		body, err := io.ReadAll(r.Body)
		if err != nil || string(body) != "message" || len(r.Trailer) != 0 {
			return errors.New("invalid upload")
		}

		return nil
	}}}

	srv := New(WithAuthDriver("observe", func(service.DriverConfig) (service.Driver, error) { return driver, nil }))
	if err := srv.AddMCP("notes", mcp.Config{URL: upstream.URL, Auth: service.Custom{Driver: "observe"}, MaxSessions: 1}); err != nil {
		t.Fatal(err)
	}
	defer srv.mcps["notes"].Close()

	token := strings.Repeat("a", 32)
	if err := srv.AddClient("app", Client{Token: token, MCP: []string{"notes"}}); err != nil {
		t.Fatal(err)
	}

	for i := range 2 {
		r := httptest.NewRequest("POST", "/v1/mcp/notes/http", strings.NewReader("message"))
		r.SetPathValue("mcp", "notes")
		r.Header.Set("Authorization", "Bearer "+token)
		r.Trailer = http.Header{"X-Test": {"synthetic-trailer"}}
		w := httptest.NewRecorder()
		srv.mcpHandler(w, r)

		id := w.Header().Get("Mcp-Session-Id")
		if w.Header().Get("WWW-Authenticate") != "" || strings.Contains(id+w.Body.String(), "synthetic") {
			t.Fatal("sensitive metadata escaped")
		}

		if i == 0 && (w.Code != 502 || id != "" || strings.Contains(w.Body.String(), "result")) {
			t.Fatal("failed observation exposed response")
		}

		if i == 1 && (w.Code != 200 || id == "" || w.Body.String() != "result") {
			t.Fatal("failed observation retained session capacity")
		}
	}

	if calls.Load() != 2 || driver.observed.Load() != 2 {
		t.Fatal("missing observation or unexpected replay")
	}
}
