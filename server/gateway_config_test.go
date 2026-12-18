package server

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"alloy/internal/wire"
	"alloy/mcp"
	"alloy/provider"
	"alloy/service"
)

// Exercise the public-to-private config mappings through the handlers, rather
// than importing engine internals or inspecting their private config fields.
func TestGatewayRegistrationMapsTransportSettings(t *testing.T) {
	const (
		token   = "gateway-config-test-token-0123456789abcdef"
		timeout = 2 * time.Minute
		payload = "\x00\xff\x01a"
	)

	var calls atomic.Int32

	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)

		if r.Header.Get("Authorization") != "Bearer server-secret" {
			t.Error("authentication mapping lost")
		}

		body, err := io.ReadAll(r.Body)
		if err != nil || string(body) != payload {
			t.Error("binary upload changed")
		}

		if r.URL.Path == "/mcp" {
			w.Header().Set("Mcp-Session-Id", "upstream-session")
		} else if r.URL.RequestURI() != "/v1/responses?keep=a%2Fb" {
			t.Errorf("unexpected target: %s", r.URL.RequestURI())
		}
	}))
	defer upstream.Close()

	auth := func(r *http.Request) error {
		for _, name := range []string{"Cookie", "X-Api-Key", "Authorization", "X-Forwarded-Host"} {
			if r.Header.Get(name) != "" {
				t.Errorf("caller %s reached authenticator", name)
			}
		}

		deadline, ok := r.Context().Deadline()

		remaining := time.Until(deadline)
		if !ok || remaining < timeout-5*time.Second || remaining > timeout {
			t.Error("gateway timeout mapping lost")
		}

		r.Header.Set("Authorization", "Bearer server-secret")

		return nil
	}
	srv := New()
	declaration := registerTestDriver(t, srv, callbackDriver{auth: auth})
	t.Cleanup(srv.closeGateways)

	config := service.HTTP{BaseURL: upstream.URL + "/v1/", Auth: declaration, Timeout: timeout, MaxRequestBytes: 4}
	if err := srv.AddHTTP("models", config); err != nil {
		t.Fatal(err)
	}

	if err := srv.AddProvider("models", provider.Config{HTTP: config}); err != nil {
		t.Fatal(err)
	}

	if err := srv.AddMCP("notes", mcp.Config{
		URL: upstream.URL + "/mcp", Auth: declaration, Timeout: timeout, MaxRequestBytes: 4,
		MaxSessions: 1, MaxConcurrentRequests: 1, SessionTTL: time.Hour,
	}); err != nil {
		t.Fatal(err)
	}

	if err := srv.AddClient("app", Client{Token: token, HTTP: []string{"models"}, Providers: []string{"models"}, MCP: []string{"notes"}}); err != nil {
		t.Fatal(err)
	}

	request := func(kind, name, path, body string) *httptest.ResponseRecorder {
		t.Helper()

		r := httptest.NewRequest("POST", path, strings.NewReader(body))
		r.SetPathValue(kind, name)
		r.Header.Set("Cookie", "key=caller")
		r.Header.Set("X-Api-Key", "caller")
		r.Header.Set("X-Forwarded-Host", "caller.example")
		r.Header.Set("Authorization", "Bearer "+token)

		w := httptest.NewRecorder()

		r.SetPathValue("path", "responses")

		switch kind {
		case "service":
			srv.httpHandler(w, r)
		case "provider":
			srv.providerHandler(w, r)
		case "mcp":
			srv.mcpHandler(w, r)
		}

		return w
	}
	for _, test := range []struct{ kind, name, path string }{
		{"service", "models", wire.HTTPGatewayPath("models") + "/responses?keep=a%2Fb"},
		{"provider", "models", wire.ProviderGatewayPath("models") + "/responses?keep=a%2Fb"},
		{"mcp", "notes", wire.MCPGatewayPath("notes")},
	} {
		if w := request(test.kind, test.name, test.path, "12345"); w.Code != http.StatusRequestEntityTooLarge {
			t.Fatalf("%s request limit lost: HTTP %d", test.kind, w.Code)
		}

		if w := request(test.kind, test.name, test.path, payload); w.Code != http.StatusOK {
			t.Fatalf("%s valid request failed: HTTP %d", test.kind, w.Code)
		}
	}

	if calls.Load() != 3 {
		t.Fatal("oversized requests reached upstream")
	}

	if w := request("mcp", "notes", wire.MCPGatewayPath("notes"), ""); w.Code != http.StatusServiceUnavailable {
		t.Fatal("MCP session limit mapping lost")
	}
}

func TestGatewayRegistrationPreservesLimitValidation(t *testing.T) {
	auth := service.NoAuth{}

	for _, test := range []struct {
		name      string
		configure func(*mcp.Config)
	}{
		{"timeout", func(c *mcp.Config) { c.Timeout = -1 }},
		{"request-bytes", func(c *mcp.Config) { c.MaxRequestBytes = -1 }},
		{"concurrency", func(c *mcp.Config) { c.MaxConcurrentRequests = -1 }},
		{"sessions", func(c *mcp.Config) { c.MaxSessions = -1 }},
		{"session-ttl", func(c *mcp.Config) { c.SessionTTL = -1 }},
	} {
		t.Run("mcp/"+test.name, func(t *testing.T) {
			srv := New()
			t.Cleanup(srv.closeGateways)

			config := mcp.Config{URL: "https://example.com/mcp", Auth: auth}
			test.configure(&config)

			if err := srv.AddMCP("test", config); err == nil {
				t.Fatal("invalid public limit was lost during internal configuration mapping")
			}
		})
	}

	for _, test := range []struct {
		name      string
		configure func(*provider.Config)
	}{
		{"timeout", func(c *provider.Config) { c.Timeout = -1 }},
		{"request-bytes", func(c *provider.Config) { c.MaxRequestBytes = -1 }},
	} {
		t.Run("provider/"+test.name, func(t *testing.T) {
			srv := New()
			t.Cleanup(srv.closeGateways)

			config := provider.Config{HTTP: service.HTTP{BaseURL: "https://example.com/v1", Auth: auth}}
			test.configure(&config)

			if err := srv.AddProvider("test", config); err == nil {
				t.Fatal("invalid public limit was lost during internal configuration mapping")
			}
		})
	}
}

func TestConcurrentRequestRegistrationBounds(t *testing.T) {
	for _, limit := range []int{-1, 0, 1, 1024, 1025, 1 << 30} {
		srv := New()
		t.Cleanup(srv.closeGateways)

		c := service.HTTP{BaseURL: "https://example.com", Auth: service.NoAuth{}, MaxConcurrentRequests: limit}
		for kind, err := range map[string]error{
			"http":     srv.AddHTTP("test", c),
			"provider": srv.AddProvider("test", provider.Config{HTTP: c}),
			"mcp":      srv.AddMCP("test", mcp.Config{URL: c.BaseURL, Auth: c.Auth, MaxConcurrentRequests: limit}),
		} {
			if (err == nil) != (limit >= 0 && limit <= 1024) {
				t.Errorf("%s: limit %d: %v", kind, limit, err)
			}
		}
	}
}
