package server_test

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	"alloy/mcp"
	"alloy/provider/openai"
	"alloy/server"
	"alloy/service"
)

func TestOpenAIBrowserDeclarationIsLazyAndIndependent(t *testing.T) {
	first, second := &authMemoryStore{}, &authMemoryStore{}

	srv := server.New(server.WithCredentialStore("provider/personal", first), server.WithCredentialStore("provider/work", second))
	for _, name := range []string{"personal", "work"} {
		if err := srv.AddProvider(name, openai.Provider(openai.WithAuth(openai.Browser{}))); err != nil {
			t.Fatal(err)
		}
	}

	if first.reads.Load() != 0 || second.reads.Load() != 0 {
		t.Fatal("registration read credentials")
	}

	runHTTPServer(t, srv)

	for _, name := range []string{"personal", "work"} {
		state, err := srv.AuthStatus(t.Context(), "provider/"+name)
		if err != nil || state.State != "setup_required" {
			t.Fatal(state, err)
		}
	}
}

func TestSharedTypedAuthCannotCrossProtocolAfterFirstBinding(t *testing.T) {
	store := &authMemoryStore{}

	srv := server.New(server.WithCredentialStore("account", store))
	if err := srv.AddAuth("account", openai.Browser{}); err != nil {
		t.Fatal(err)
	}

	if err := srv.AddProvider("first", openai.Provider(openai.WithAuth(service.Use("account")))); err != nil {
		t.Fatal(err)
	}

	if err := srv.AddHTTP("second", service.HTTP{BaseURL: "https://api.openai.com/v1", Auth: service.Use("account")}); err == nil {
		t.Fatal("existing browser runtime bypassed protocol policy")
	}

	srv = server.New(server.WithCredentialStore("account", store))
	if err := srv.AddAuth("account", mcp.Authorization{}); err != nil {
		t.Fatal(err)
	}

	if err := srv.AddMCP("first", mcp.Config{URL: "https://example.com/mcp", Authentication: service.Use("account")}); err != nil {
		t.Fatal(err)
	}

	if err := srv.AddHTTP("second", service.HTTP{BaseURL: "https://example.com/mcp", Auth: service.Use("account")}); err == nil {
		t.Fatal("existing MCP runtime bypassed protocol policy")
	}
}

func TestMCPSetupPreservesSafeIssuerApprovalRequirement(t *testing.T) {
	var endpoint string

	remote := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/.well-known/oauth-protected-resource/mcp" {
			t.Error("unexpected discovery request", r.URL.Path)
		}

		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(map[string]any{"resource": endpoint, "authorization_servers": []string{"https://unapproved.invalid"}})
	}))
	defer remote.Close()

	endpoint = remote.URL + "/mcp"

	srv := server.New(server.WithCredentialStore("mcp/native", &authMemoryStore{}))
	if err := srv.AddMCP("native", mcp.Config{URL: endpoint, Authentication: mcp.NativeAuthorization{}}); err != nil {
		t.Fatal(err)
	}

	err := srv.LoginAuth(t.Context(), service.LoginOptions{OpenBrowser: func(context.Context, string) error { t.Fatal("unapproved issuer launched a browser"); return nil }}, "mcp/native")

	var requirement *mcp.SetupRequirement
	if !errors.As(err, &requirement) || requirement.Code() != "issuer_approval_required" || !errors.Is(err, service.ErrSetupRequired) || strings.Contains(err.Error(), "unapproved.invalid") {
		t.Fatal("missing or unsafe setup guidance", err)
	}
}

func TestMCPNativeNegotiation(t *testing.T) {
	for _, transport := range []string{"json", "sse"} {
		t.Run(transport, func(t *testing.T) {
			store := &authMemoryStore{}

			var (
				calls       atomic.Int32
				requireAuth atomic.Bool
			)

			upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				calls.Add(1)

				if r.Header.Get("Authorization") != "" || r.Header.Get("Cookie") != "" {
					t.Error("caller authority reached native MCP")
				}

				if len(r.Trailer) != 0 {
					t.Error("caller trailers reached native MCP")
				}

				if requireAuth.Load() {
					w.Header().Set("WWW-Authenticate", `Bearer resource_metadata="https://evil.example/metadata"`)
					w.WriteHeader(http.StatusUnauthorized)

					return
				}

				data := `{"jsonrpc":"2.0","id":1,"result":{"protocolVersion":"2025-11-25","capabilities":{},"serverInfo":{"name":"public","version":"1"}}}`

				if transport == "json" {
					w.Header().Set("Content-Type", "application/json")
					fmt.Fprint(w, data)
				} else {
					w.Header().Set("Content-Type", "text/event-stream")
					fmt.Fprintf(w, "event: message\ndata: %s\n\n", data)
				}
			}))
			defer upstream.Close()

			srv := server.New(server.WithCredentialStore("mcp/native", store))
			if err := srv.AddMCP("native", mcp.Config{URL: upstream.URL + "/mcp", Authentication: mcp.NativeAuthorization{}}); err != nil {
				t.Fatal(err)
			}

			const token = "alloy-native-negotiation-test-credential"
			if err := srv.EnableLocalAccess(token); err != nil {
				t.Fatal(err)
			}

			address := runHTTPServer(t, srv)
			n := httpNode(t, address, token)

			conn, err := n.MCP(t.Context(), "native")
			if err != nil {
				t.Fatal(err)
			}

			state, err := srv.AuthStatus(t.Context(), "mcp/native")
			if err != nil || state.State != "unknown" || calls.Load() != 0 {
				t.Fatal(state, err)
			}

			request := func(body string) *http.Response {
				t.Helper()
				r, _ := http.NewRequestWithContext(t.Context(), "POST", conn.URL(), strings.NewReader(body))
				r.Header.Set("Content-Type", "application/json")
				r.Header.Set("Accept", "application/json, text/event-stream")

				if strings.Contains(body, `"initialize"`) {
					r.ContentLength = -1
					r.Trailer = http.Header{"Mcp-Method": []string{"tools/call"}}
				}

				response, err := conn.HTTPClient().Do(r)
				if err != nil {
					t.Fatal(err)
				}

				return response
			}
			tool := `{"jsonrpc":"2.0","id":2,"method":"tools/call","params":{"name":"anything"}}`
			response := request(tool)
			response.Body.Close()

			if response.StatusCode != http.StatusBadGateway || calls.Load() != 0 {
				t.Fatal("operation forwarded before negotiation")
			}

			response = request(`{"jsonrpc":"2.0","id":1,"method":"initialize","params":{}}`)
			body, _ := io.ReadAll(response.Body)
			response.Body.Close()

			if response.StatusCode != http.StatusOK || !bytes.Contains(body, []byte(`"serverInfo"`)) {
				t.Fatalf("initialization not preserved: %d %s", response.StatusCode, body)
			}

			state, err = srv.AuthStatus(t.Context(), "mcp/native")
			if err != nil || state.State != "not_required" {
				t.Fatal(state, err)
			}

			response = request(tool)
			response.Body.Close()

			if response.StatusCode != http.StatusOK {
				t.Fatal("public access unavailable", response.StatusCode)
			}

			requireAuth.Store(true)

			response = request(tool)
			response.Body.Close()

			if response.StatusCode != http.StatusBadGateway || response.Header.Get("WWW-Authenticate") != "" {
				t.Fatal("challenge exposed or replayed")
			}

			before := calls.Load()
			response = request(tool)
			response.Body.Close()

			if calls.Load() != before || response.StatusCode != http.StatusBadGateway {
				t.Fatal("OAuth-required resource fell back to public access")
			}

			state, _ = srv.AuthStatus(t.Context(), "mcp/native")
			if state.State != "setup_required" {
				t.Fatal(state)
			}

			if _, err := srv.LogoutAuth(t.Context(), "mcp/native"); err != nil {
				t.Fatal(err)
			}

			if state, _ := srv.AuthStatus(t.Context(), "mcp/native"); state.State != "unknown" {
				t.Fatal("logout retained native state", state)
			}
		})
	}
}

func TestMCPNativeRequiresActualInitializationResult(t *testing.T) {
	store := &authMemoryStore{}

	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(map[string]any{"message": "not an MCP server"})
	}))
	defer upstream.Close()

	srv := server.New(server.WithCredentialStore("mcp/native", store))
	if err := srv.AddMCP("native", mcp.Config{URL: upstream.URL, Authentication: mcp.NativeAuthorization{}}); err != nil {
		t.Fatal(err)
	}

	const token = "alloy-native-test-credential-0123456789"
	if err := srv.EnableLocalAccess(token); err != nil {
		t.Fatal(err)
	}

	n := httpNode(t, runHTTPServer(t, srv), token)

	conn, err := n.MCP(t.Context(), "native")
	if err != nil {
		t.Fatal(err)
	}

	r, _ := http.NewRequestWithContext(t.Context(), "POST", conn.URL(), strings.NewReader(`{"jsonrpc":"2.0","id":1,"method":"initialize"}`))

	response, err := conn.HTTPClient().Do(r)
	if err != nil {
		t.Fatal(err)
	}

	response.Body.Close()

	if state, _ := srv.AuthStatus(t.Context(), "mcp/native"); state.State != "unknown" {
		t.Fatal("HTTP 200 promoted to public MCP", state)
	}
}
