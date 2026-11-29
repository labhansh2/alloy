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
)

func TestMCPRegistrationAndAuthorization(t *testing.T) {
	srv := New()

	config := mcp.Config{URL: "https://example.com/mcp", Auth: func(*http.Request) error { return nil }}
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

func TestMCPPreflight(t *testing.T) {
	srv := New()
	if err := srv.AddMCP("notes", mcp.Config{
		URL: "https://example.com/mcp", Auth: func(*http.Request) error { t.Error("preflight made an upstream request"); return nil },
		CheckAuth: func(context.Context) error { return errors.New("setup required") },
	}); err != nil {
		t.Fatal(err)
	}

	if err := srv.Run(context.Background()); err == nil || !strings.Contains(err.Error(), "MCP") {
		t.Fatalf("missing preflight failure: %v", err)
	}

	if srv.Addr() != "" {
		t.Fatal("listener opened despite failed preflight")
	}

	select {
	case <-srv.Ready():
		t.Fatal("failed server became ready")
	default:
	}
}
