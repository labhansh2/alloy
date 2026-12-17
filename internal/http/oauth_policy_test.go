package http

import (
	"bytes"
	"context"
	"crypto"
	"crypto/rand"
	"crypto/rsa"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"alloy/credentials"

	"github.com/coreos/go-oidc/v3/oidc"
	"golang.org/x/oauth2"
)

func TestOAuthPolicyValidation(t *testing.T) {
	const endpoint = "https://auth.example.com"

	base := siwcPolicyConfig(endpoint)
	if _, err := NewOAuthProfile(base, &policyMemoryRecord{}); err != nil {
		t.Fatal("valid policy rejected", err)
	}

	for _, tc := range []struct {
		name   string
		modify func(*OAuthProfileConfig)
	}{
		{"static-and-dynamic", func(config *OAuthProfileConfig) { config.ClientID = "static" }},
		{"invalid-initial-client", func(config *OAuthProfileConfig) { config.Policy.Dynamic.InitialClientID = "bad client" }},
		{"unsafe-callback", func(config *OAuthProfileConfig) { config.Policy.Dynamic.CallbackPath = "/callback/../escape" }},
		{"callback-control-character", func(config *OAuthProfileConfig) { config.Policy.Dynamic.CallbackPath = "/callback\n" }},
		{"partial-agent-hint", func(config *OAuthProfileConfig) { config.Policy.Dynamic.AgentHint = "" }},
		{"reserved-agent-hint-param", func(config *OAuthProfileConfig) { config.Policy.Dynamic.AgentHintParam = "state" }},
		{"jwks-outside-issuer", func(config *OAuthProfileConfig) { config.Policy.Identity.JWKSURL = "https://keys.example.com/jwks" }},
		{"invalid-host-param", func(config *OAuthProfileConfig) { config.Policy.Identity.HostIDParam = "host id" }},
		{"reserved-host-param", func(config *OAuthProfileConfig) { config.Policy.Identity.HostIDParam = "code_challenge" }},
		{"duplicate-policy-param", func(config *OAuthProfileConfig) {
			config.Policy.Dynamic.AgentHintParam = config.Policy.Identity.HostIDParam
		}},
		{"unrequested-required-scope", func(config *OAuthProfileConfig) {
			config.Policy.RequiredScopes = append(config.Policy.RequiredScopes, "another.scope")
		}},
		{"invalid-method", func(config *OAuthProfileConfig) { config.Policy.Method = "bad method" }},
		{"invalid-lifetime", func(config *OAuthProfileConfig) { config.Policy.Token.MaxLifetime = 367 * 24 * time.Hour }},
		{"invalid-request-method", func(config *OAuthProfileConfig) { config.Policy.AllowedRequests[0].Method = "get" }},
		{"invalid-request-path", func(config *OAuthProfileConfig) { config.Policy.AllowedRequests[0].Path = "/v1/../admin" }},
		{"restrictions-without-resource", func(config *OAuthProfileConfig) { config.Resource = "" }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			config := siwcPolicyConfig(endpoint)
			tc.modify(&config)

			if _, err := NewOAuthProfile(config, &policyMemoryRecord{}); err == nil {
				t.Fatal("invalid policy accepted")
			}
		})
	}
}

func seedPolicyRecord(t *testing.T, manager *OAuthProfile, store *policyMemoryRecord, config OAuthProfileConfig) {
	t.Helper()

	saved := oauthProfileRecord{
		AuthorizationURL: config.AuthorizationURL,
		TokenURL:         config.TokenURL,
		HostID:           "urn:uuid:11111111-1111-1111-1111-111111111111",
		ClientID:         "oaiapp_test",
		Subject:          "subject",
		IDToken:          "old-id-token",
		Scope:            strings.Join(config.Scopes, " "),
		Token: &oauth2.Token{
			AccessToken:  "old-access",
			RefreshToken: "old-refresh",
			TokenType:    "Bearer",
			Expiry:       time.Now().Add(-time.Hour),
		},
	}

	if err := store.WithRecord(t.Context(), func(record credentials.Record) error { return saveOAuthProfile(record, saved) }); err != nil {
		t.Fatal(err)
	}
}

func TestOAuthPolicyRefreshFailures(t *testing.T) {
	for _, tc := range []struct {
		name       string
		status     int
		body       string
		terminal   bool
		clearToken bool
		scope      string
	}{
		{name: "missing-rotation", body: `{"access_token":"new-access","token_type":"Bearer","expires_in":3600}`},
		{name: "same-rotation", body: `{"access_token":"new-access","refresh_token":"old-refresh","token_type":"Bearer","expires_in":3600}`},
		{name: "invalid-rotated-token", body: `{"access_token":"new-access","refresh_token":"bad token","token_type":"Bearer","expires_in":3600}`},
		{name: "lifetime-exceeded", body: `{"access_token":"new-access","refresh_token":"new-refresh","token_type":"Bearer","expires_in":3601}`},
		{name: "revoked", status: http.StatusBadRequest, body: `{"error":"invalid_grant"}`, terminal: true},
		{name: "scope-loss", body: `{"access_token":"new-access","refresh_token":"new-refresh","token_type":"Bearer","expires_in":3600,"scope":"openid email"}`, terminal: true, clearToken: true, scope: "openid email"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.Method != http.MethodPost || r.URL.Path != "/token" {
					t.Error("unexpected refresh destination")
				}

				if err := r.ParseForm(); err != nil {
					t.Error(err)
				}

				if r.Form.Get("client_id") != "oaiapp_test" || r.Form.Get("refresh_token") != "old-refresh" ||
					r.Form.Get("resource") != "https://api.openai.com/v1" || r.Form.Get("grant_type") != "refresh_token" {
					t.Error("refresh form lost policy settings")
				}

				w.Header().Set("Content-Type", "application/json")

				if tc.status != 0 {
					w.WriteHeader(tc.status)
				}

				_, _ = w.Write([]byte(tc.body))
			}))
			defer upstream.Close()

			config := siwcPolicyConfig(upstream.URL)
			store := &policyMemoryRecord{}

			manager, err := NewOAuthProfile(config, store)
			if err != nil {
				t.Fatal(err)
			}

			seedPolicyRecord(t, manager, store, config)
			previous := bytes.Clone(store.data)

			err = manager.Check(t.Context())
			if tc.terminal {
				if err != ErrLoginRequired {
					t.Fatalf("terminal refresh error = %v", err)
				}
			} else if err != ErrUnavailable {
				t.Fatalf("transient refresh error = %v", err)
			}

			if !tc.terminal {
				if !bytes.Equal(previous, store.data) {
					t.Fatal("rejected refresh changed saved authority")
				}

				return
			}

			var saved oauthProfileRecord

			if err := store.WithRecord(t.Context(), func(record credentials.Record) error {
				loaded, _, err := manager.load(record)
				saved = loaded
				return err
			}); err != nil {
				t.Fatal(err)
			}

			if saved.HostID != "urn:uuid:11111111-1111-1111-1111-111111111111" || saved.ClientID != "oaiapp_test" ||
				saved.Subject != "subject" || saved.IDToken != "old-id-token" || saved.Logouts != 0 {
				t.Fatalf("terminal refresh lost registration metadata: %+v", saved)
			}

			if tc.clearToken {
				if saved.Token != nil || saved.Scope != tc.scope {
					t.Fatalf("scope loss retained bearer authority: %+v", saved)
				}
			} else if saved.Token != nil || saved.Scope != "" {
				t.Fatalf("revocation retained bearer authority: %+v", saved)
			}

			if state, err := manager.Inspect(t.Context()); err != nil || state != "setup_required" {
				t.Fatal(state, err)
			}
		})
	}
}

func TestOAuthPolicyLoginTokenRules(t *testing.T) {
	for _, tc := range []struct {
		name      string
		body      map[string]any
		expected  error
		wantToken bool
		wantScope string
	}{
		{
			name:      "valid",
			body:      map[string]any{"access_token": "valid-access", "refresh_token": "valid-refresh", "token_type": "Bearer", "expires_in": 3600, "scope": strings.Join(siwcPolicyConfig("").Scopes, " ")},
			wantToken: true,
			wantScope: strings.Join(siwcPolicyConfig("").Scopes, " "),
		},
		{
			name:     "missing-expiry",
			body:     map[string]any{"access_token": "valid-access", "refresh_token": "valid-refresh", "token_type": "Bearer", "scope": strings.Join(siwcPolicyConfig("").Scopes, " ")},
			expected: ErrUnavailable,
		},
		{
			name:     "lifetime-exceeded",
			body:     map[string]any{"access_token": "valid-access", "refresh_token": "valid-refresh", "token_type": "Bearer", "expires_in": 3601, "scope": strings.Join(siwcPolicyConfig("").Scopes, " ")},
			expected: ErrUnavailable,
		},
		{
			name:     "missing-scope-response",
			body:     map[string]any{"access_token": "valid-access", "refresh_token": "valid-refresh", "token_type": "Bearer", "expires_in": 3600},
			expected: ErrUnavailable,
		},
		{
			name:     "missing-refresh-token",
			body:     map[string]any{"access_token": "valid-access", "token_type": "Bearer", "expires_in": 3600, "scope": strings.Join(siwcPolicyConfig("").Scopes, " ")},
			expected: ErrUnavailable,
		},
		{
			name:      "missing-required-scopes",
			body:      map[string]any{"access_token": "valid-access", "refresh_token": "valid-refresh", "token_type": "Bearer", "expires_in": 3600, "scope": "openid email"},
			expected:  ErrLoginRequired,
			wantScope: "openid email",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Content-Type", "application/json")
				_ = json.NewEncoder(w).Encode(tc.body)
			}))
			defer upstream.Close()

			config := siwcPolicyConfig(upstream.URL)
			config.Policy.Identity = nil
			config.Policy.RequiredScopes = []string{"resource.invoke", "chatgpt.tokens.use.direct"}

			store := &policyMemoryRecord{}

			manager, err := NewOAuthProfile(config, store)
			if err != nil {
				t.Fatal(err)
			}

			err = manager.Login(t.Context(), false, func(ctx context.Context, link string) error {
				target, err := url.Parse(link)
				if err != nil {
					return err
				}

				values := target.Query()

				callback, err := url.Parse(values.Get("redirect_uri"))
				if err != nil {
					return err
				}

				query := url.Values{"code": {"test-code"}, "state": {values.Get("state")}, "client_id": {"oaiapp_test"}}
				callback.RawQuery = query.Encode()

				r, err := http.NewRequestWithContext(ctx, http.MethodGet, callback.String(), nil)
				if err != nil {
					return err
				}

				response, err := http.DefaultClient.Do(r)
				if err != nil {
					return err
				}

				return response.Body.Close()
			})
			if tc.expected != nil && !errors.Is(err, tc.expected) {
				t.Fatalf("login error = %v, want %v", err, tc.expected)
			} else if tc.expected == nil && err != nil {
				t.Fatal(err)
			}

			var saved oauthProfileRecord

			if err := store.WithRecord(t.Context(), func(record credentials.Record) error {
				loaded, _, err := manager.load(record)
				saved = loaded
				return err
			}); err != nil {
				t.Fatal(err)
			}

			if (saved.Token != nil) != tc.wantToken || saved.Scope != tc.wantScope {
				t.Fatalf("unexpected saved authority: %+v", saved)
			}
		})
	}
}

func TestOAuthPolicyRejectsUnissuedCallbackClient(t *testing.T) {
	var (
		exchanges atomic.Int32
		endpoint  string
	)

	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		exchanges.Add(1)
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"access_token":"new-access","refresh_token":"new-refresh","token_type":"Bearer","expires_in":3600}`))
	}))
	defer upstream.Close()

	endpoint = upstream.URL
	config := siwcPolicyConfig(endpoint)
	store := &policyMemoryRecord{}

	manager, err := NewOAuthProfile(config, store)
	if err != nil {
		t.Fatal(err)
	}

	err = manager.Login(t.Context(), false, func(ctx context.Context, link string) error {
		target, err := url.Parse(link)
		if err != nil {
			return err
		}

		values := target.Query()
		if values.Get("client_id") != "dynamic_agent_client" {
			t.Fatal("initial authorization did not use the initial client")
		}

		callback, err := url.Parse(values.Get("redirect_uri"))
		if err != nil {
			return err
		}

		query := url.Values{"code": {"test-code"}, "state": {values.Get("state")}, "client_id": {"dynamic_agent_client"}}
		callback.RawQuery = query.Encode()

		r, err := http.NewRequestWithContext(ctx, http.MethodGet, callback.String(), nil)
		if err != nil {
			return err
		}

		response, err := http.DefaultClient.Do(r)
		if err != nil {
			return err
		}
		defer response.Body.Close()

		if response.StatusCode != http.StatusBadRequest {
			return fmt.Errorf("unissued client callback returned %d", response.StatusCode)
		}

		return nil
	})
	if err == nil {
		t.Fatal("callback with initial client accepted as issued registration")
	}

	if exchanges.Load() != 0 {
		t.Fatal("invalid callback reached token exchange")
	}
}

func TestOAuthPolicyRejectsInvalidIdentityToken(t *testing.T) {
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}

	var (
		nonce    string
		endpoint string
	)

	var (
		authorizations atomic.Int32
		exchanges      atomic.Int32
	)

	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if err := r.ParseForm(); err != nil {
			t.Error(err)
		}

		exchanges.Add(1)

		if r.Form.Get("client_id") != "oaiapp_test" {
			t.Error("issued client was not used for exchange")
		}

		idToken := signedPolicyIDToken(t, key, endpoint, "oaiapp_test", "subject", "wrong-nonce")

		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"access_token": "new-access", "refresh_token": "new-refresh", "id_token": idToken,
			"scope": strings.Join(siwcPolicyConfig("").Scopes, " "), "token_type": "Bearer", "expires_in": 3600,
		})
	}))
	defer upstream.Close()

	endpoint = upstream.URL
	config := siwcPolicyConfig(endpoint)
	store := &policyMemoryRecord{}

	manager, err := NewOAuthProfile(config, store)
	if err != nil {
		t.Fatal(err)
	}

	manager.keys = &oidc.StaticKeySet{PublicKeys: []crypto.PublicKey{&key.PublicKey}}

	err = manager.Login(t.Context(), false, func(ctx context.Context, link string) error {
		authorizations.Add(1)

		target, err := url.Parse(link)
		if err != nil {
			return err
		}

		values := target.Query()

		nonce = values.Get("nonce")
		if nonce == "" {
			t.Fatal("identity policy omitted nonce")
		}

		callback, err := url.Parse(values.Get("redirect_uri"))
		if err != nil {
			return err
		}

		query := url.Values{"code": {"test-code"}, "state": {values.Get("state")}, "client_id": {"oaiapp_test"}}
		callback.RawQuery = query.Encode()

		r, err := http.NewRequestWithContext(ctx, http.MethodGet, callback.String(), nil)
		if err != nil {
			return err
		}

		response, err := http.DefaultClient.Do(r)
		if err != nil {
			return err
		}
		defer response.Body.Close()

		return nil
	})
	if err == nil {
		t.Fatal("ID token with mismatched nonce accepted")
	}

	if authorizations.Load() != 1 || exchanges.Load() != 1 {
		t.Fatalf("authorizations=%d exchanges=%d", authorizations.Load(), exchanges.Load())
	}

	var saved oauthProfileRecord

	if err := store.WithRecord(t.Context(), func(record credentials.Record) error {
		loaded, _, err := manager.load(record)
		saved = loaded
		return err
	}); err != nil {
		t.Fatal(err)
	}

	if saved.HostID == "" || saved.ClientID != "" || saved.Subject != "" || saved.IDToken != "" || saved.Token != nil || saved.Scope != "" {
		t.Fatalf("failed identity verification saved authority: %+v", saved)
	}
}
