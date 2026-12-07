package auth

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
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
)

type memoryStore struct {
	mu       sync.Mutex
	data     []byte
	failSave bool
	failLoad bool
}

func (s *memoryStore) WithRecord(ctx context.Context, fn func(credentials.Record) error) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	if err := ctx.Err(); err != nil {
		return err
	}

	return fn(s)
}

func (s *memoryStore) Load() ([]byte, error) {
	if s.failLoad {
		return nil, errors.New("storage unavailable")
	}

	if s.data == nil {
		return nil, os.ErrNotExist
	}

	return append([]byte(nil), s.data...), nil
}

func (s *memoryStore) Save(data []byte) error {
	if s.failSave {
		return errors.New("storage unavailable")
	}

	s.data = append([]byte(nil), data...)

	return nil
}

type oauthMock struct {
	registrations  atomic.Int32
	exchanges      atomic.Int32
	refreshes      atomic.Int32
	invalidGrant   atomic.Bool
	wrongIssuer    atomic.Bool
	wrongWorkspace atomic.Bool
	noPKCE         atomic.Bool
	inactive       atomic.Bool
	challenge      string
	redirect       string
}

func newTestManager(t *testing.T) (*Manager, *memoryStore, *oauthMock) {
	t.Helper()

	store := &memoryStore{}
	mock := &oauthMock{}

	var origin string

	remote := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")

		switch r.URL.Path {
		case "/.well-known/oauth-authorization-server":
			challenge := `"S256"`
			if mock.noPKCE.Load() {
				challenge = `"plain"`
			}

			_, _ = fmt.Fprintf(w, `{"issuer":%q,"authorization_endpoint":%q,"token_endpoint":%q,"registration_endpoint":%q,"response_types_supported":["code"],"code_challenge_methods_supported":[%s],"token_endpoint_auth_methods_supported":["none"],"authorization_response_iss_parameter_supported":true}`, origin, origin+"/authorize", origin+"/token", origin+"/register", challenge)
		case "/.well-known/oauth-protected-resource/mcp":
			_, _ = fmt.Fprintf(w, `{"resource":%q,"authorization_servers":[%q]}`, origin+"/mcp", origin)
		case "/register":
			mock.registrations.Add(1)

			var registration struct {
				RedirectURIs []string `json:"redirect_uris"`
				Method       string   `json:"token_endpoint_auth_method"`
				Scope        string   `json:"scope"`
			}
			if err := json.NewDecoder(r.Body).Decode(&registration); err != nil {
				t.Error(err)
			}

			if registration.Method != "none" || registration.Scope != "default" || len(registration.RedirectURIs) != 1 {
				t.Error("unexpected registration request")
			}

			_, _ = fmt.Fprintf(w, `{"client_id":"registered-client","token_endpoint_auth_method":"none","redirect_uris":[%q]}`, registration.RedirectURIs[0])
		case "/introspect":
			if err := r.ParseForm(); err != nil {
				t.Error(err)
			}

			if r.Form.Get("client_id") != "registered-client" || r.Form.Get("token") == "" {
				t.Error("invalid introspection binding")
			}

			_, _ = fmt.Fprintf(w, `{"active":%v,"client_id":"registered-client","user_id":"user-one","workspace_id":"workspace-one"}`, !mock.inactive.Load())
		case "/token":
			if err := r.ParseForm(); err != nil {
				t.Error(err)
			}

			if r.Form.Get("client_id") != "registered-client" || r.Form.Get("resource") != origin+"/mcp" {
				t.Error("client/resource binding lost")
			}

			switch r.Form.Get("grant_type") {
			case "authorization_code":
				mock.exchanges.Add(1)

				if r.Form.Get("code") != "authorization-code" || r.Form.Get("redirect_uri") != mock.redirect {
					t.Error("exchange changed code/redirect")
				}

				challenge := sha256.Sum256([]byte(r.Form.Get("code_verifier")))
				if base64.RawURLEncoding.EncodeToString(challenge[:]) != mock.challenge {
					t.Error("PKCE verifier mismatch")
				}

				workspace := "workspace-one"
				if mock.wrongWorkspace.Load() {
					workspace = "workspace-two"
				}

				_, _ = fmt.Fprintf(w, `{"access_token":"initial-access","refresh_token":"refresh-one","token_type":"Bearer","expires_in":3600,"user_id":"user-one","workspace_id":%q}`, workspace)
			case "refresh_token":
				mock.refreshes.Add(1)

				if r.Form.Get("refresh_token") != "refresh-one" {
					t.Error("refresh reused or changed token unexpectedly")
				}

				if mock.invalidGrant.Load() {
					w.WriteHeader(400)
					_, _ = io.WriteString(w, `{"error":"invalid_grant","error_description":"secret"}`)

					return
				}

				_, _ = io.WriteString(w, `{"access_token":"refreshed-access","refresh_token":"refresh-two","token_type":"Bearer","expires_in":3600}`)
			default:
				t.Error("unexpected grant")
			}
		default:
			t.Errorf("unexpected upstream path %s", r.URL.Path)
			w.WriteHeader(404)
		}
	}))
	t.Cleanup(remote.Close)
	origin = remote.URL

	m, err := New(Config{
		URL: origin + "/mcp", Store: store, Scopes: []string{"default"},
		TokenEnv: "EXAMPLE_MCP_TOKEN", IntrospectionURL: origin + "/introspect",
		IdentityFields: []string{"user_id", "workspace_id"},
	})
	if err != nil {
		t.Fatal(err)
	}

	m.env = func(string) string { return "" }
	m.output = func(string) {}
	m.browser = func(ctx context.Context, link string) error {
		u, err := url.Parse(link)
		if err != nil {
			return err
		}

		q := u.Query()
		if u.Scheme+"://"+u.Host != origin || q.Get("scope") != "default" || q.Get("code_challenge_method") != "S256" || q.Get("resource") != m.endpoint {
			t.Error("unexpected authorization parameters")
		}

		mock.challenge, mock.redirect = q.Get("code_challenge"), q.Get("redirect_uri")
		// An unrelated callback must not consume the pending login.
		wrong, err := http.Get(mock.redirect + "?state=wrong&code=attacker")
		if err != nil {
			return err
		}

		wrong.Body.Close()

		if wrong.StatusCode != 400 {
			t.Error("wrong state accepted")
		}

		issuer := origin
		if mock.wrongIssuer.Load() {
			issuer = "https://attacker.example"
		}

		callback := mock.redirect + "?" + url.Values{"state": {q.Get("state")}, "code": {"authorization-code"}, "iss": {issuer}}.Encode()
		r, _ := http.NewRequestWithContext(ctx, "GET", callback, nil)

		response, err := http.DefaultClient.Do(r)
		if err != nil {
			return err
		}

		response.Body.Close()
		// Even a valid callback cannot be replayed.
		replay, err := http.Get(callback)
		if err != nil {
			return err
		}

		replay.Body.Close()

		if replay.StatusCode != 400 {
			t.Error("callback replay accepted")
		}

		return nil
	}

	return m, store, mock
}

func expire(t *testing.T, m *Manager, store *memoryStore) {
	t.Helper()

	if err := store.WithRecord(context.Background(), func(record credentials.Record) error {
		saved, err := m.load(record)
		if err != nil {
			return err
		}
		saved.Token.Expiry = time.Now().Add(-time.Hour)
		return save(record, saved)
	}); err != nil {
		t.Fatal(err)
	}
}

func TestBrowserLoginReuseAndSerializedRefresh(t *testing.T) {
	m, store, mock := newTestManager(t)
	if err := m.Check(context.Background()); err == nil || !strings.Contains(err.Error(), "explicit server login") {
		t.Fatal("missing setup guidance")
	}

	if mock.registrations.Load() != 0 {
		t.Fatal("preflight started login")
	}

	if err := m.Login(context.Background(), "browser"); err != nil {
		t.Fatal(err)
	}

	if err := m.Login(context.Background(), "browser"); err != nil {
		t.Fatal(err)
	}

	if mock.registrations.Load() != 1 || mock.exchanges.Load() != 1 {
		t.Fatal("valid saved login was not reused")
	}

	expire(t, m, store)

	var wg sync.WaitGroup
	for range 8 {
		wg.Go(func() {
			r, _ := http.NewRequest("POST", m.endpoint, nil)
			if err := m.Authenticate(r); err != nil {
				t.Error(err)
			}

			if r.Header.Get("Authorization") != "Bearer refreshed-access" {
				t.Error("wrong upstream authority")
			}
		})
	}

	wg.Wait()

	if mock.refreshes.Load() != 1 {
		t.Fatal("refreshes were not serialized across record load/refresh/save")
	}

	var saved savedConnection
	if err := json.Unmarshal(store.data, &saved); err != nil {
		t.Fatal(err)
	}

	if saved.Token.RefreshToken != "refresh-two" || saved.Identity["workspace_id"] != "workspace-one" {
		t.Fatal("rotation or identity was lost")
	}
}

func TestInvalidGrantRequiresExplicitReauthorizationAndRetainsRegistration(t *testing.T) {
	m, store, mock := newTestManager(t)
	if err := m.Login(context.Background(), ""); err != nil {
		t.Fatal(err)
	}

	expire(t, m, store)
	mock.invalidGrant.Store(true)

	for range 2 {
		if err := m.Check(context.Background()); err == nil || strings.Contains(err.Error(), "secret") {
			t.Fatal("terminal refresh not surfaced safely")
		}
	}

	if mock.refreshes.Load() != 1 || mock.exchanges.Load() != 1 {
		t.Fatal("invalid grant retried or implicit browser login started")
	}

	mock.wrongWorkspace.Store(true)

	if err := m.Login(context.Background(), ""); err == nil || !strings.Contains(err.Error(), "identity changed") {
		t.Fatalf("identity change accepted: %v", err)
	}

	if mock.registrations.Load() != 1 {
		t.Fatal("reauthorization replaced the registered client")
	}

	mock.wrongWorkspace.Store(false)

	if err := m.Login(context.Background(), ""); err != nil {
		t.Fatal(err)
	}
}

func TestRejectsIssuerAndMissingPKCE(t *testing.T) {
	for _, kind := range []string{"issuer", "pkce"} {
		t.Run(kind, func(t *testing.T) {
			m, store, mock := newTestManager(t)
			if kind == "issuer" {
				mock.wrongIssuer.Store(true)
			} else {
				mock.noPKCE.Store(true)
			}

			if err := m.Login(context.Background(), ""); err == nil {
				t.Fatal("unsafe login accepted")
			}

			if mock.exchanges.Load() != 0 {
				t.Fatal("unsafe login exchanged code")
			}

			if len(store.data) > 0 {
				var saved savedConnection

				_ = json.Unmarshal(store.data, &saved)
				if saved.Token != nil {
					t.Fatal("unsafe token saved")
				}
			}
		})
	}
}

func TestEnvironmentTokenAndStorageFailures(t *testing.T) {
	m, err := New(Config{URL: "https://resource.example/mcp", Store: &memoryStore{},
		TokenEnv: "EXAMPLE_MCP_TOKEN",
	})
	if err != nil {
		t.Fatal(err)
	}

	m.output = func(string) {}

	m.env = func(string) string { return "dedicated-mcp-token" }
	if err := m.Login(context.Background(), ""); err != nil {
		t.Fatal(err)
	}

	r, _ := http.NewRequest("POST", m.endpoint, nil)
	if err := m.Authenticate(r); err != nil || r.Header.Get("Authorization") != "Bearer dedicated-mcp-token" {
		t.Fatal("environment token not applied")
	}

	r, _ = http.NewRequest("POST", "https://attacker.example/mcp", nil)
	if err := m.Authenticate(r); err == nil {
		t.Fatal("credentials sent outside endpoint")
	}

	m.env = func(string) string { return "bad token" }
	if err := m.Check(context.Background()); err == nil {
		t.Fatal("invalid environment token accepted")
	}

	m, store, mock := newTestManager(t)
	store.failSave = true

	if err := m.Login(context.Background(), ""); err == nil {
		t.Fatal("storage failure ignored")
	}

	if mock.exchanges.Load() != 0 {
		t.Fatal("browser consent proceeded without durable registration")
	}

	store.failLoad = true

	if err := m.Login(context.Background(), ""); err == nil {
		t.Fatal("read failure ignored")
	}
}

func TestBrowserCancellationRetainsRegistration(t *testing.T) {
	m, store, mock := newTestManager(t)
	ctx, cancel := context.WithCancel(context.Background())

	m.browser = func(context.Context, string) error { cancel(); return nil }
	if err := m.Login(ctx, ""); !errors.Is(err, context.Canceled) {
		t.Fatalf("cancellation: %v", err)
	}

	var saved savedConnection
	if err := json.Unmarshal(store.data, &saved); err != nil {
		t.Fatal(err)
	}

	if saved.Config.ClientID == "" || saved.Token != nil || mock.exchanges.Load() != 0 {
		t.Fatal("cancellation lost registration or saved tokens")
	}
}

func TestRefreshedTokenIsNotUsedIfPersistenceFails(t *testing.T) {
	m, store, _ := newTestManager(t)
	if err := m.Login(context.Background(), ""); err != nil {
		t.Fatal(err)
	}

	expire(t, m, store)
	store.failSave = true

	r, _ := http.NewRequest("POST", m.endpoint, nil)
	if err := m.Authenticate(r); err == nil || r.Header.Get("Authorization") != "" {
		t.Fatal("unpersisted rotation was used")
	}
}

func TestCorruptRecordsAndForeignOriginsFailClosed(t *testing.T) {
	m, store, mock := newTestManager(t)
	store.data = []byte(`{"config":{"ClientID":"do-not-overwrite"}}`)
	before := string(store.data)

	if err := m.Login(context.Background(), ""); err == nil {
		t.Fatal("corrupt record accepted")
	}

	if string(store.data) != before || mock.registrations.Load() != 0 {
		t.Fatal("corrupt record overwritten")
	}

	r, _ := http.NewRequest("GET", "https://attacker.example/token", nil)
	if _, err := m.client.Do(r); err == nil {
		t.Fatal("OAuth HTTP client accepted an unapproved origin")
	}
}

func TestExplicitLoginRecoversRevokedButUnexpiredToken(t *testing.T) {
	m, _, mock := newTestManager(t)
	if err := m.Login(context.Background(), ""); err != nil {
		t.Fatal(err)
	}

	mock.inactive.Store(true)

	if err := m.Login(context.Background(), ""); err != nil {
		t.Fatal(err)
	}

	if mock.registrations.Load() != 1 || mock.exchanges.Load() != 2 {
		t.Fatal("explicit setup did not recover revoked credentials using existing registration")
	}
}

func TestPreRegisteredClientWithSeparateIssuer(t *testing.T) {
	var (
		resourceURL string
		issuedToken atomic.Bool
	)

	issuer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		base := "http://" + r.Host

		w.Header().Set("Content-Type", "application/json")

		switch r.URL.Path {
		case "/.well-known/oauth-authorization-server/team":
			fmt.Fprintf(w, `{"issuer":%q,"authorization_endpoint":%q,"token_endpoint":%q,"response_types_supported":["code"],"code_challenge_methods_supported":["S256"]}`, base+"/team", base+"/authorize", base+"/token")
		case "/token":
			if err := r.ParseForm(); err != nil {
				t.Error(err)
			}

			if r.Form.Get("client_id") != "existing-client" || r.Form.Get("resource") != resourceURL || r.Form.Get("code_verifier") == "" {
				t.Error("exchange lost client, resource, or PKCE binding")
			}

			issuedToken.Store(true)
			io.WriteString(w, `{"access_token":"existing-client-access","token_type":"Bearer","expires_in":3600}`)
		default:
			t.Errorf("unexpected issuer request: %s", r.URL.Path)
			http.NotFound(w, r)
		}
	}))
	defer issuer.Close()

	resource := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/.well-known/oauth-protected-resource/team/tools" {
			t.Errorf("unexpected resource request: %s", r.URL.Path)
			http.NotFound(w, r)

			return
		}

		w.Header().Set("Content-Type", "application/json")
		fmt.Fprintf(w, `{"resource":%q,"authorization_servers":[%q]}`, resourceURL, issuer.URL+"/team")
	}))
	defer resource.Close()

	resourceURL = resource.URL + "/team/tools"

	unapproved, err := New(Config{URL: resourceURL, Store: &memoryStore{}})
	if err != nil {
		t.Fatal(err)
	}

	var requirement *SetupRequirement
	if err := unapproved.Login(context.Background(), "browser"); !errors.As(err, &requirement) || requirement.Code() != "issuer_approval_required" {
		t.Fatalf("unapproved cross-origin issuer: %v", err)
	}

	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}

	redirect := "http://" + listener.Addr().String() + "/oauth/callback"
	listener.Close()

	store := &memoryStore{}

	m, err := New(Config{
		URL: resourceURL, Store: store, Issuer: issuer.URL + "/team",
		ClientID: "existing-client", RedirectURL: redirect, Scopes: []string{"tools:read"},
	})
	if err != nil {
		t.Fatal(err)
	}

	m.output = func(string) {}

	m.browser = func(ctx context.Context, link string) error {
		u, err := url.Parse(link)
		if err != nil {
			return err
		}

		q := u.Query()
		if q.Get("redirect_uri") != redirect || q.Get("scope") != "tools:read" || q.Get("code_challenge_method") != "S256" {
			t.Error("authorization request did not use configured public client settings")
		}

		query := url.Values{"state": {q.Get("state")}, "code": {"test-code"}}

		response, err := http.Get(redirect + "?" + query.Encode())
		if err != nil {
			return err
		}

		response.Body.Close()

		if response.StatusCode != http.StatusOK {
			t.Errorf("callback status: %d", response.StatusCode)
		}

		return nil
	}
	if err := m.Login(context.Background(), "browser"); err != nil {
		t.Fatal(err)
	}

	request, _ := http.NewRequest(http.MethodPost, resourceURL, nil)
	if err := m.Authenticate(request); err != nil || !issuedToken.Load() ||
		request.Header.Get("Authorization") != "Bearer existing-client-access" {
		t.Fatalf("expected configured OAuth client bearer token: %v", err)
	}

	// A record cannot be used for a second endpoint on the same origin.
	other, err := New(Config{URL: resource.URL + "/other", Store: store})
	if err != nil {
		t.Fatal(err)
	}

	if err := other.Check(context.Background()); err == nil {
		t.Fatal("credential record accepted for a different resource")
	}
}
