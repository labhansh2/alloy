package server

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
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
