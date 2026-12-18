package server_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"alloy/credentials"
	"alloy/mcp"
	"alloy/node"
	"alloy/provider"
	"alloy/provider/anthropic"
	"alloy/provider/custom"
	"alloy/provider/google"
	"alloy/provider/openai"
	"alloy/server"
	"alloy/service"
)

type authMemoryStore struct {
	mu    sync.Mutex
	data  []byte
	reads atomic.Int32
}

func (s *authMemoryStore) WithRecord(ctx context.Context, work func(credentials.Record) error) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	if err := ctx.Err(); err != nil {
		return err
	}

	return work(s)
}
func (s *authMemoryStore) Load() ([]byte, error) {
	s.reads.Add(1)

	if s.data == nil {
		return nil, os.ErrNotExist
	}

	return append([]byte(nil), s.data...), nil
}
func (s *authMemoryStore) Save(data []byte) error { s.data = append([]byte(nil), data...); return nil }
func (s *authMemoryStore) Delete(ctx context.Context) error {
	return s.WithRecord(ctx, func(credentials.Record) error { s.data = nil; return nil })
}

func runHTTPServer(t *testing.T, srv *server.Server) string {
	t.Helper()

	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)

	go func() { done <- srv.Run(ctx) }()

	t.Cleanup(func() {
		cancel()

		select {
		case err := <-done:
			if err != nil {
				t.Errorf("shutdown: %v", err)
			}
		case <-time.After(10 * time.Second):
			t.Error("server did not stop")
		}
	})

	select {
	case <-srv.Ready():
	case <-time.After(10 * time.Second):
		t.Fatal("server did not become ready")
	}

	return "http://" + srv.Addr()
}

func httpNode(t *testing.T, address, token string) *node.Node {
	t.Helper()

	n, err := node.New(node.Config{Name: "release-monitor", ServerURL: address, ClientToken: token})
	if err != nil {
		t.Fatal(err)
	}

	return n
}

func TestNativeHTTPInlineLifecycle(t *testing.T) {
	t.Setenv("DEPLOYMENT_KEY", "ambient-not-selected")

	var calls atomic.Int32

	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)

		if r.URL.Path != "/v1/rollouts" || r.URL.RawQuery != "environment=production" {
			t.Error("native path/query changed")
		}

		if r.Header.Get("X-Deployment-Key") != "managed-secret" || r.Header.Get("Authorization") != "" || r.Header.Get("Cookie") != "" || r.Header.Get("Forwarded") != "" {
			t.Error("upstream authority was not isolated")
		}

		w.Header().Set("Set-Cookie", "upstream-secret=yes")
		w.Header().Set("WWW-Authenticate", "upstream-only")
		w.WriteHeader(http.StatusAccepted)
		_, _ = io.WriteString(w, `{"rollout":"healthy"}`)
	}))
	defer upstream.Close()

	store := &authMemoryStore{}

	srv := server.New(server.WithCredentialStore("http/deployments", store))
	if err := srv.AddHTTP("deployments", service.HTTP{BaseURL: upstream.URL + "/v1", Auth: service.APIKey{Header: "X-Deployment-Key", SetupURL: "https://deployments.example.com/keys"}}); err != nil {
		t.Fatal(err)
	}

	if store.reads.Load() != 0 {
		t.Fatal("registration read credentials")
	}

	token := strings.Repeat("a", 32)
	if err := srv.AddClient("monitor", server.Client{Token: token, HTTP: []string{"deployments"}}); err != nil {
		t.Fatal(err)
	}

	address := runHTTPServer(t, srv)

	conn, err := httpNode(t, address, token).HTTP(t.Context(), "deployments")
	if err != nil {
		t.Fatal(err)
	}

	if strings.Contains(fmt.Sprintf("%#v", conn), token) {
		t.Fatal("connection leaked credentials")
	}

	call := func() *http.Response {
		t.Helper()
		req, _ := http.NewRequestWithContext(t.Context(), "GET", conn.BaseURL()+"rollouts?environment=production", nil)
		req.Header.Set("X-Deployment-Key", "caller-key")
		req.Header.Set("Cookie", "caller-cookie=yes")
		req.Header.Set("Forwarded", "caller-identity")

		resp, err := conn.HTTPClient().Do(req)
		if err != nil {
			t.Fatal(err)
		}

		t.Cleanup(func() { _ = resp.Body.Close() })

		return resp
	}

	status, err := srv.AuthStatus(t.Context(), "http/deployments")
	if err != nil || status.State != "setup_required" || status.Setup.URL == "" {
		t.Fatalf("missing setup status: %+v %v", status, err)
	}

	if resp := call(); resp.StatusCode != http.StatusBadGateway || calls.Load() != 0 {
		t.Fatal("missing login forwarded or used ambient credentials")
	}

	inputs := 0

	options := service.LoginOptions{ReadSecret: func(context.Context) (string, error) { inputs++; return "managed-secret", nil }}
	if err := srv.LoginAuth(t.Context(), options, "http/deployments"); err != nil {
		t.Fatal(err)
	}

	if err := srv.LoginAuth(t.Context(), options); err != nil || inputs != 1 {
		t.Fatal("valid credentials were not reused")
	}

	resp := call()

	body, _ := io.ReadAll(resp.Body)
	if resp.StatusCode != http.StatusAccepted || string(body) != `{"rollout":"healthy"}` || resp.Header.Get("Set-Cookie") != "" || resp.Header.Get("WWW-Authenticate") != "" {
		t.Fatal("native response isolation failed")
	}

	status, err = srv.AuthStatus(t.Context(), "http/deployments")
	if err != nil || status.State != "ready" {
		t.Fatal("setup did not update availability")
	}

	if affected, err := srv.LogoutAuth(t.Context(), "http/deployments"); err != nil || len(affected) != 1 {
		t.Fatal("logout failed")
	}

	if resp := call(); resp.StatusCode != http.StatusBadGateway || calls.Load() != 1 {
		t.Fatal("logout retained authority")
	}

	if !srv.RevokeClient("monitor") {
		t.Fatal("revoke failed")
	}

	if resp := call(); resp.StatusCode != http.StatusUnauthorized {
		t.Fatal("cached connection bypassed revocation")
	}
}

func TestHTTPNamedSharingAndProtocolGrants(t *testing.T) {
	var calls atomic.Int32

	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)

		if r.Header.Get("Authorization") != "Bearer shared-key" {
			t.Error("shared key not applied")
		}
	}))
	defer upstream.Close()

	srv := server.New(server.WithCredentialStore("work", &authMemoryStore{}))
	if err := srv.AddAuth("work", service.APIKey{}); err != nil {
		t.Fatal(err)
	}

	config := service.HTTP{BaseURL: upstream.URL, Auth: service.Use("work", service.Bearer())}
	if err := srv.AddHTTP("api", config); err != nil {
		t.Fatal(err)
	}

	if err := srv.AddProvider("api", custom.Provider(config)); err != nil {
		t.Fatal(err)
	}

	if err := srv.AddMCP("api", mcp.Config{URL: upstream.URL, Auth: service.Use("work", service.Bearer())}); err != nil {
		t.Fatal(err)
	}

	inputs := 0
	if err := srv.LoginAuth(t.Context(), service.LoginOptions{ReadSecret: func(context.Context) (string, error) { inputs++; return "shared-key", nil }}, "work", "http/api", "provider/api", "mcp/api"); err != nil || inputs != 1 {
		t.Fatalf("shared setup was not deduplicated: %v, inputs=%d", err, inputs)
	}

	token := strings.Repeat("b", 32)
	if err := srv.AddClient("provider-only", server.Client{Token: token, Providers: []string{"api"}}); err != nil {
		t.Fatal(err)
	}

	mcpToken := strings.Repeat("m", 32)
	if err := srv.AddClient("mcp-only", server.Client{Token: mcpToken, MCP: []string{"api"}}); err != nil {
		t.Fatal(err)
	}

	address := runHTTPServer(t, srv)

	n := httpNode(t, address, token)
	if _, err := n.HTTP(t.Context(), "api"); err == nil {
		t.Fatal("provider grant implied HTTP access")
	}

	if _, err := n.MCP(t.Context(), "api"); err == nil {
		t.Fatal("provider grant implied MCP access")
	}

	conn, err := n.Provider(t.Context(), "api")
	if err != nil {
		t.Fatal(err)
	}

	req, _ := http.NewRequestWithContext(t.Context(), "GET", conn.BaseURL()+"rollouts", nil)
	req.Header.Set("Authorization", "Bearer "+conn.Token())

	resp, err := conn.HTTPClient().Do(req)
	if err != nil {
		t.Fatal(err)
	}

	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusOK || calls.Load() != 1 {
		t.Fatal("native provider did not use shared authentication")
	}

	mcpConn, err := httpNode(t, address, mcpToken).MCP(t.Context(), "api")
	if err != nil {
		t.Fatal(err)
	}

	mcpReq, _ := http.NewRequestWithContext(t.Context(), "POST", mcpConn.URL(), strings.NewReader(`{"jsonrpc":"2.0","id":1,"method":"initialize"}`))
	mcpReq.Header.Set("Content-Type", "application/json")

	mcpResp, err := mcpConn.HTTPClient().Do(mcpReq)
	if err != nil {
		t.Fatal(err)
	}

	_ = mcpResp.Body.Close()
	if mcpResp.StatusCode != 200 || calls.Load() != 2 {
		t.Fatal("MCP did not use the common profile")
	}

	if affected, err := srv.LogoutAuth(t.Context(), "work"); err != nil || len(affected) != 3 {
		t.Fatal("shared logout did not report consumers")
	}
}

func TestHTTPRegistrationValidation(t *testing.T) {
	key := service.APIKey{Header: "X-Key", Source: service.Environment("TEST_KEY")}
	for _, config := range []service.HTTP{
		{BaseURL: "https://example.com"},
		{BaseURL: "http://example.com", Auth: key},
		{BaseURL: "https://example.com?key=secret", Auth: key},
		{BaseURL: "https://example.com/a/../b", Auth: key},
		{BaseURL: "https://example.com", Auth: service.APIKey{Source: service.Environment("TEST_KEY")}},
		{BaseURL: "https://example.com", Auth: service.APIKey{Header: "Host", Source: service.Environment("TEST_KEY")}},
		{BaseURL: "https://example.com", Auth: service.APIKey{Header: "X-Key", Source: service.Environment("bad-name")}},
		{BaseURL: "https://example.com", Auth: service.APIKey{Header: "X-Key", Source: service.Source{Env: "TEST_KEY"}}},
		{BaseURL: "https://example.com", Auth: service.APIKey{Header: "X-Key"}},
		{BaseURL: "https://example.com", Auth: service.Use("missing")},
		{BaseURL: "https://example.com", Auth: service.Use("missing", service.Header("X-Key"), service.Bearer())},
		{BaseURL: "https://example.com", Auth: service.Custom{Driver: "missing"}},
		{BaseURL: "https://example.com", Auth: key, Timeout: -1},
		{BaseURL: "https://example.com", Auth: key, MaxRequestBytes: -1},
	} {
		if err := server.New().AddHTTP("api", config); err == nil {
			t.Fatalf("invalid configuration accepted: %+v", config)
		}
	}

	srv := server.New()
	if err := srv.AddAuth("work", key); err != nil {
		t.Fatal(err)
	}

	if err := srv.AddHTTP("first", service.HTTP{BaseURL: "https://example.com/v1", Auth: service.Use("work")}); err != nil {
		t.Fatal(err)
	}

	if err := srv.AddHTTP("second", service.HTTP{BaseURL: "https://different.example.com/v1", Auth: service.Use("work")}); err == nil {
		t.Fatal("shared profile rebound across origins")
	}

	if err := srv.AddHTTP("second", service.HTTP{BaseURL: "https://example.com/v2", Auth: service.Use("work")}); err != nil {
		t.Fatal(err)
	}

	if err := srv.AddAuth("nested", service.Use("work")); err == nil {
		t.Fatal("nested profile accepted")
	}

	if err := srv.AddClient("unknown", server.Client{Token: strings.Repeat("c", 32), HTTP: []string{"missing"}}); err == nil {
		t.Fatal("unknown HTTP grant accepted")
	}
}

func TestProfileMetadataAndInjectedStoreIsolation(t *testing.T) {
	store := &authMemoryStore{}
	makeServer := func(name, setup string) *server.Server {
		t.Helper()

		srv := server.New(server.WithCredentialStore("http/"+name, store))
		if err := srv.AddHTTP(name, service.HTTP{BaseURL: "https://deployments.example.com/v1", Auth: service.APIKey{Header: "X-Key", SetupURL: setup}}); err != nil {
			t.Fatal(err)
		}

		return srv
	}

	first := makeServer("deployments", "https://deployments.example.com/old-key-guide")
	if err := first.LoginAuth(t.Context(), service.LoginOptions{ReadSecret: func(context.Context) (string, error) { return "saved-key", nil }}); err != nil {
		t.Fatal(err)
	}

	updated := makeServer("deployments", "https://deployments.example.com/new-key-guide")
	if status, err := updated.AuthStatus(t.Context(), "http/deployments"); err != nil || status.State != "ready" {
		t.Fatal("updating setup guidance invalidated authority")
	}

	other := makeServer("unrelated", "https://deployments.example.com/new-key-guide")
	if _, err := other.AuthStatus(t.Context(), "http/unrelated"); !errors.Is(err, service.ErrUnavailable) {
		t.Fatal("accidentally shared injected store reused another profile's authority")
	}
}

func TestExplicitEnvironmentSetupError(t *testing.T) {
	t.Setenv("MISSING_DEPLOYMENT_KEY", "")

	srv := server.New()
	if err := srv.AddHTTP("deployments", service.HTTP{BaseURL: "https://deployments.example.com/v1", Auth: service.APIKey{Header: "X-Key", Source: service.Environment("MISSING_DEPLOYMENT_KEY")}}); err != nil {
		t.Fatal(err)
	}

	if err := srv.LoginAuth(t.Context(), service.LoginOptions{}); !errors.Is(err, service.ErrSetupRequired) {
		t.Fatalf("missing environment authority was not distinguished: %v", err)
	}

	status, err := srv.AuthStatus(t.Context(), "http/deployments")
	if err != nil || status.Setup.Environment != "MISSING_DEPLOYMENT_KEY" || status.State != "setup_required" {
		t.Fatal("environment setup metadata missing")
	}
}

func TestKnownProviderAuthPolicy(t *testing.T) {
	t.Setenv("TEST_KEY", "")

	for name, config := range map[string]provider.Config{
		"openai":    openai.Provider(openai.WithAuth(service.APIKey{Source: service.Environment("TEST_KEY")})),
		"anthropic": anthropic.Provider(anthropic.WithAuth(service.APIKey{Source: service.Environment("TEST_KEY")})),
		"google":    google.Provider(google.WithAuth(service.APIKey{Source: service.Environment("TEST_KEY")})),
	} {
		srv := server.New()
		if err := srv.AddProvider(name, config); err != nil {
			t.Fatalf("%s: %v", name, err)
		}

		status, err := srv.AuthStatus(t.Context(), "provider/"+name)
		if err != nil || status.State != "setup_required" || status.Setup.URL == "" {
			t.Fatalf("%s defaults missing", name)
		}

		config.Auth = service.OAuth{}
		if err := server.New().AddProvider(name, config); err == nil {
			t.Fatalf("%s accepted arbitrary OAuth", name)
		}
	}
}

func TestGenericOAuthAcrossHTTPAndProvider(t *testing.T) {
	callback, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}

	redirect := "http://" + callback.Addr().String() + "/callback"
	_ = callback.Close()

	var (
		exchanges   atomic.Int32
		rejectProbe atomic.Bool
	)

	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/token" {
			exchanges.Add(1)

			_ = r.ParseForm()
			if r.Form.Get("client_id") != "deployment-client" || r.Form.Get("resource") != "https://deployments.example.com" {
				t.Error("OAuth configuration mapping lost")
			}

			w.Header().Set("Content-Type", "application/json")

			if r.Form.Get("grant_type") == "refresh_token" {
				_, _ = io.WriteString(w, `{"access_token":"rotated-deployment-key","refresh_token":"rotated-refresh","token_type":"Bearer","expires_in":3600}`)
				return
			}

			_, _ = io.WriteString(w, `{"access_token":"oauth-deployment-key","refresh_token":"refresh","token_type":"Bearer","expires_in":3600}`)

			return
		}

		if r.URL.Path != "/v1/rollouts" || (r.Header.Get("Authorization") != "Bearer oauth-deployment-key" && r.Header.Get("Authorization") != "Bearer rotated-deployment-key") {
			t.Error("OAuth authority was not applied to the upstream")
		}

		if rejectProbe.Load() {
			w.WriteHeader(http.StatusForbidden)
		}
	}))
	defer upstream.Close()

	store := &authMemoryStore{}

	srv := server.New(server.WithCredentialStore("deployments", store))
	if err := srv.AddAuth("deployments", service.OAuth{
		AuthorizationURL: upstream.URL + "/authorize", TokenURL: upstream.URL + "/token", ClientID: "deployment-client", RedirectURL: redirect, Resource: "https://deployments.example.com",
	}); err != nil {
		t.Fatal(err)
	}

	config := service.HTTP{BaseURL: upstream.URL + "/v1", Auth: service.Use("deployments"), Verify: &service.Verification{Path: "rollouts"}}
	if err := srv.AddHTTP("deployments", config); err != nil {
		t.Fatal(err)
	}

	if err := srv.AddProvider("deployments", custom.Provider(config)); err != nil {
		t.Fatal(err)
	}

	retargeted := config

	retargeted.BaseURL += "/other"
	if err := srv.AddProvider("different", custom.Provider(retargeted)); err == nil {
		t.Fatal("named OAuth profile rebound to a different endpoint")
	}

	retargeted = config

	retargeted.Auth = service.Use("deployments", service.Header("X-API-Key"))
	if err := srv.AddProvider("different", custom.Provider(retargeted)); err == nil {
		t.Fatal("named bearer OAuth profile rebound to an incompatible application")
	}

	token, nativeToken := strings.Repeat("d", 32), strings.Repeat("p", 32)
	if err := srv.AddClient("monitor", server.Client{Token: token, HTTP: []string{"deployments"}}); err != nil {
		t.Fatal(err)
	}

	if err := srv.AddClient("native", server.Client{Token: nativeToken, Providers: []string{"deployments"}}); err != nil {
		t.Fatal(err)
	}

	address := runHTTPServer(t, srv)
	node := httpNode(t, address, token)
	native := httpNode(t, address, nativeToken)

	if _, err := node.Provider(t.Context(), "deployments"); err == nil {
		t.Fatal("HTTP grant implied provider access")
	}

	if _, err := native.HTTP(t.Context(), "deployments"); err == nil {
		t.Fatal("provider grant implied HTTP access")
	}

	if exchanges.Load() != 0 {
		t.Fatal("startup or connection discovery exchanged a token")
	}

	if err := srv.LoginAuth(t.Context(), service.LoginOptions{OpenBrowser: func(ctx context.Context, link string) error {
		u, _ := url.Parse(link)
		r, _ := http.NewRequestWithContext(ctx, "GET", u.Query().Get("redirect_uri")+"?code=approved&state="+url.QueryEscape(u.Query().Get("state")), nil)
		resp, err := http.DefaultClient.Do(r)
		if err != nil {
			return err
		}
		return resp.Body.Close()
	}}, "http/deployments", "provider/deployments"); err != nil {
		t.Fatal(err)
	}

	conn, err := node.HTTP(t.Context(), "deployments")
	if err != nil {
		t.Fatal(err)
	}

	nativeConn, err := native.Provider(t.Context(), "deployments")
	if err != nil {
		t.Fatal(err)
	}

	for _, c := range []struct {
		url, token string
		client     *http.Client
	}{
		{conn.BaseURL(), "", conn.HTTPClient()},
		{nativeConn.BaseURL(), nativeConn.Token(), nativeConn.HTTPClient()},
	} {
		req, _ := http.NewRequestWithContext(t.Context(), "GET", c.url+"rollouts", nil)
		if c.token != "" {
			req.Header.Set("Authorization", "Bearer "+c.token)
		}

		resp, err := c.client.Do(req)
		if err != nil {
			t.Fatal(err)
		}

		_ = resp.Body.Close()
		if resp.StatusCode != http.StatusOK {
			t.Fatal("OAuth request failed", resp.Status)
		}
	}

	if exchanges.Load() != 1 {
		t.Fatal("shared profile logged in more than once")
	}

	for _, resource := range []string{"http/deployments", "provider/deployments"} {
		status, err := srv.AuthStatus(t.Context(), resource)
		if err != nil || status.Verification.State != "verified" {
			t.Fatal(status, err)
		}
	}
	// Expire only the access token. Inspection must not refresh; explicit verify
	// may rotate authority, and a later resource rejection must not roll it back.
	if err := store.WithRecord(t.Context(), func(record credentials.Record) error {
		data, err := record.Load()
		if err != nil {
			return err
		}
		var envelope struct {
			Version int    `json:"version"`
			Binding string `json:"binding"`
			Data    []byte `json:"data"`
		}
		if err := json.Unmarshal(data, &envelope); err != nil {
			return err
		}
		var saved map[string]json.RawMessage
		if err := json.Unmarshal(envelope.Data, &saved); err != nil {
			return err
		}
		var token map[string]json.RawMessage
		if err := json.Unmarshal(saved["token"], &token); err != nil {
			return err
		}
		token["expiry"], _ = json.Marshal(time.Now().Add(-time.Hour))
		saved["token"], _ = json.Marshal(token)
		envelope.Data, _ = json.Marshal(saved)
		data, err = json.Marshal(envelope)
		if err != nil {
			return err
		}
		return record.Save(data)
	}); err != nil {
		t.Fatal(err)
	}

	status, err := srv.AuthStatus(t.Context(), "http/deployments")
	if err != nil || status.State != "renewal_required" || status.Verification.State != "stale" || exchanges.Load() != 1 {
		t.Fatal("inspection renewed expired authority", status, err)
	}

	rejectProbe.Store(true)

	result, err := srv.VerifyAuth(t.Context(), "http/deployments")
	if !errors.Is(err, service.ErrVerificationFailed) || result.State != "forbidden" || exchanges.Load() != 2 {
		t.Fatal(result, err)
	}

	status, err = srv.AuthStatus(t.Context(), "provider/deployments")
	if err != nil || status.State != "ready" || status.Verification.State != "stale" {
		t.Fatal("probe restored consumed authority or shared resource evidence", status, err)
	}

	rejectProbe.Store(false)

	if result, err := srv.VerifyAuth(t.Context(), "http/deployments"); err != nil || result.State != "verified" || exchanges.Load() != 2 {
		t.Fatal("rotated authority was not preserved", result, err)
	}
}

func TestOAuthPolicyLogoutRetention(t *testing.T) {
	for _, tc := range []struct {
		name   string
		retain bool
		method string
	}{
		{"retained-registration", true, "custom_oauth_policy"},
		{"generic-delete", false, "oauth"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			callback, err := net.Listen("tcp", "127.0.0.1:0")
			if err != nil {
				t.Fatal(err)
			}

			redirect := "http://" + callback.Addr().String() + "/callback"
			_ = callback.Close()

			upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path != "/token" {
					return
				}

				w.Header().Set("Content-Type", "application/json")
				_, _ = io.WriteString(w, `{"access_token":"policy-access","refresh_token":"policy-refresh","token_type":"Bearer","expires_in":3600,"scope":"deployments.read"}`)
			}))
			defer upstream.Close()

			store := &authMemoryStore{}
			srv := server.New(server.WithCredentialStore("deployments", store))

			auth := service.OAuth{
				AuthorizationURL: upstream.URL + "/authorize", TokenURL: upstream.URL + "/token",
				ClientID: "policy-client", RedirectURL: redirect, Resource: "https://deployments.example.com", Scopes: []string{"deployments.read"},
			}
			if tc.retain {
				auth.Policy = &service.OAuthPolicy{Method: tc.method, RetainRegistration: true}
			}

			if err := srv.AddAuth("deployments", auth); err != nil {
				t.Fatal(err)
			}

			if err := srv.AddHTTP("deployments", service.HTTP{BaseURL: upstream.URL, Auth: service.Use("deployments")}); err != nil {
				t.Fatal(err)
			}

			if err := srv.LoginAuth(t.Context(), service.LoginOptions{OpenBrowser: func(ctx context.Context, link string) error {
				u, _ := url.Parse(link)
				r, _ := http.NewRequestWithContext(ctx, "GET", u.Query().Get("redirect_uri")+"?code=approved&state="+url.QueryEscape(u.Query().Get("state")), nil)
				resp, err := http.DefaultClient.Do(r)
				if err != nil {
					return err
				}
				return resp.Body.Close()
			}}, "http/deployments"); err != nil {
				t.Fatal(err)
			}

			status, err := srv.AuthStatus(t.Context(), "http/deployments")
			if err != nil || status.State != "ready" || status.Setup.Method != tc.method {
				t.Fatal(status, err)
			}

			if _, err := srv.LogoutAuth(t.Context(), "http/deployments"); err != nil {
				t.Fatal(err)
			}

			store.mu.Lock()
			retained := store.data != nil
			store.mu.Unlock()

			if retained != tc.retain {
				t.Fatalf("retained=%t after logout", retained)
			}

			status, err = srv.AuthStatus(t.Context(), "http/deployments")
			if err != nil || status.State != "setup_required" {
				t.Fatal(status, err)
			}
		})
	}
}

func TestPublicHTTPStreamingAndLimits(t *testing.T) {
	cancelled := make(chan struct{})

	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "" {
			t.Error("Alloy authority reached public upstream")
		}

		if r.URL.Path == "/redirect" {
			http.Redirect(w, r, "/outside", http.StatusFound)
			return
		}

		if r.URL.Path == "/stream" {
			_, _ = io.WriteString(w, "progress\n")
			w.(http.Flusher).Flush()
			<-r.Context().Done()
			close(cancelled)
		}
	}))
	defer upstream.Close()

	srv := server.New()
	if err := srv.AddHTTP("public", service.HTTP{BaseURL: upstream.URL, Auth: service.NoAuth{}, MaxRequestBytes: 4}); err != nil {
		t.Fatal(err)
	}

	token := strings.Repeat("e", 32)
	if err := srv.AddClient("monitor", server.Client{Token: token, HTTP: []string{"public"}}); err != nil {
		t.Fatal(err)
	}

	address := runHTTPServer(t, srv)

	conn, err := httpNode(t, address, token).HTTP(t.Context(), "public")
	if err != nil {
		t.Fatal(err)
	}

	for _, tc := range []struct {
		path, body string
		status     int
	}{{"upload", "12345", http.StatusRequestEntityTooLarge}, {"redirect", "", http.StatusBadGateway}} {
		r, _ := http.NewRequestWithContext(t.Context(), "POST", conn.BaseURL()+tc.path, strings.NewReader(tc.body))

		resp, err := conn.HTTPClient().Do(r)
		if err != nil {
			t.Fatal(err)
		}

		_ = resp.Body.Close()
		if resp.StatusCode != tc.status {
			t.Fatalf("%s: status=%d", tc.path, resp.StatusCode)
		}
	}

	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()

	r, _ := http.NewRequestWithContext(ctx, "GET", conn.BaseURL()+"stream", nil)

	resp, err := conn.HTTPClient().Do(r)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()

	buf := make([]byte, len("progress\n"))
	if _, err := io.ReadFull(resp.Body, buf); err != nil || string(buf) != "progress\n" {
		t.Fatal("progress was buffered instead of streamed")
	}

	cancel()

	select {
	case <-cancelled:
	case <-time.After(5 * time.Second):
		t.Fatal("cancellation did not reach upstream")
	}
}

type companyDriver struct{ inspections, logins, requests atomic.Int32 }

func (d *companyDriver) Inspect(context.Context) (service.Status, error) {
	d.inspections.Add(1)
	return service.Status{State: "ready", Setup: service.Setup{Method: "company"}}, nil
}
func (d *companyDriver) Login(context.Context, service.LoginOptions) error {
	d.logins.Add(1)
	return nil
}
func (d *companyDriver) Authenticate(*http.Request) error {
	d.requests.Add(1)
	return errors.New("must-not-escape-secret")
}

func TestTrustedDriverLifecycle(t *testing.T) {
	driver := &companyDriver{}

	srv := server.New(server.WithCredentialStore("http/company", &authMemoryStore{}), server.WithAuthDriver("company", func(config service.DriverConfig) (service.Driver, error) {
		if config.Endpoint != "https://company.example.com/v1" || config.Store == nil {
			t.Error("driver dependencies missing")
		}

		return driver, nil
	}))
	if err := srv.AddHTTP("company", service.HTTP{BaseURL: "https://company.example.com/v1", Auth: service.Custom{Driver: "company"}}); err != nil {
		t.Fatal(err)
	}

	if driver.inspections.Load()+driver.logins.Load()+driver.requests.Load() != 0 {
		t.Fatal("registration executed lifecycle methods")
	}

	if _, err := srv.AuthStatus(t.Context(), "http/company"); err != nil {
		t.Fatal(err)
	}

	if err := srv.LoginAuth(t.Context(), service.LoginOptions{}); err != nil {
		t.Fatal(err)
	}

	if driver.inspections.Load() != 1 || driver.logins.Load() != 1 {
		t.Fatal("custom lifecycle not used")
	}

	token := strings.Repeat("f", 32)
	if err := srv.AddClient("company-user", server.Client{Token: token, HTTP: []string{"company"}}); err != nil {
		t.Fatal(err)
	}

	address := runHTTPServer(t, srv)

	conn, err := httpNode(t, address, token).HTTP(t.Context(), "company")
	if err != nil {
		t.Fatal(err)
	}

	req, _ := http.NewRequestWithContext(t.Context(), "GET", conn.BaseURL()+"deployments", nil)

	resp, err := conn.HTTPClient().Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()

	body, _ := io.ReadAll(resp.Body)
	if resp.StatusCode != 502 || strings.Contains(string(body), "must-not-escape-secret") || driver.requests.Load() != 1 {
		t.Fatal("custom driver failure was not safely handled")
	}
}

func TestDeclarativeGoogleRetainsVendorPolicy(t *testing.T) {
	t.Setenv("EXPLICIT_GOOGLE_KEY", "explicit-google-key")
	t.Setenv("GOOGLE_API_KEY", "ambient-not-selected")

	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("X-Goog-Api-Key") != "explicit-google-key" || r.Header.Get("X-Goog-User-Project") != "" || r.Header.Get("Authorization") != "" || r.URL.Query().Has("key") || r.URL.Query().Has("access_token") || r.URL.Query().Get("alt") != "sse" {
			t.Error("declarative Google auth lost vendor authority policy")
		}

		if r.Header.Get("X-Forwarded-Port") != "" || r.Header.Get("X-Real-IP") != "" || r.Header.Get("X-Request-Id") != "request-id" {
			t.Error("gateway stripped the wrong caller headers")
		}
	}))
	defer upstream.Close()

	config := google.Provider(google.WithAuth(service.APIKey{Source: service.Environment("EXPLICIT_GOOGLE_KEY")}))
	config.BaseURL = upstream.URL

	srv := server.New()
	if err := srv.AddProvider("google", config); err != nil {
		t.Fatal(err)
	}

	token := strings.Repeat("g", 32)
	if err := srv.AddClient("google-user", server.Client{Token: token, Providers: []string{"google"}}); err != nil {
		t.Fatal(err)
	}

	address := runHTTPServer(t, srv)

	conn, err := httpNode(t, address, token).Provider(t.Context(), "google")
	if err != nil {
		t.Fatal(err)
	}

	req, _ := http.NewRequestWithContext(t.Context(), "GET", conn.BaseURL()+"models?key=caller&access_token=caller&alt=sse", nil)
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("X-Goog-User-Project", "caller-project")
	req.Header.Set("X-Forwarded-Port", "9000")
	req.Header.Set("X-Real-IP", "192.0.2.1")
	req.Header.Set("X-Request-Id", "request-id")

	// Send caller headers directly to the server, bypassing SDK-side stripping.
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}

	_ = resp.Body.Close()
	if resp.StatusCode != 200 {
		t.Fatal("declarative Google request failed")
	}
}

// A version-one record from d5fed04 must survive a setup guide and path change.
func TestSavedKeyBindingCompatibility(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())

	const saved = `{"version":1,"binding":"8e3d2df292da2f71fbfeb0c13d935aaf316ae569a630cb1d7ec31d866b9d78c9","data":"c2F2ZWQta2V5"}`

	store := &authMemoryStore{data: []byte(saved)}
	for _, header := range []string{"X-Key", "Authorization"} {
		srv := server.New(server.WithName("fixture"), server.WithCredentialStore("http/key", store))
		if err := srv.AddHTTP("key", service.HTTP{BaseURL: "https://example.com/v2", Auth: service.APIKey{Header: header}}); err != nil {
			t.Fatal(err)
		}

		status, err := srv.AuthStatus(t.Context(), "http/key")
		if header == "X-Key" {
			if err != nil || status.State != "ready" {
				t.Fatal(status, err)
			}

			continue
		}

		if !errors.Is(err, service.ErrUnavailable) {
			t.Fatal("accepted incompatible application", err)
		}

		if err := srv.LoginAuth(t.Context(), service.LoginOptions{Replace: true, ReadSecret: func(context.Context) (string, error) { t.Fatal("prompted for incompatible record"); return "", nil }}); !errors.Is(err, service.ErrUnavailable) || string(store.data) != saved {
			t.Fatal("incompatible record not preserved", err)
		}
	}
}
