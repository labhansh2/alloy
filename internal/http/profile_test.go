package http_test

import (
	"bytes"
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
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"alloy/credentials"
	auth "alloy/internal/http"
	"alloy/service"
	"golang.org/x/oauth2"
)

func TestBoundProfilePreventsRebinding(t *testing.T) {
	store := &memoryStore{}
	bound := auth.BoundStore(store, "original-binding")

	profile, err := auth.NewKeyProfile(bound, "Authorization", "")
	if err != nil {
		t.Fatal(err)
	}

	if _, err := profile.Login(t.Context(), false, func(context.Context) (string, error) { return "private-key", nil }, nil); err != nil {
		t.Fatal(err)
	}

	changed, _ := auth.NewKeyProfile(auth.BoundStore(store, "changed-endpoint"), "Authorization", "")
	if _, err := changed.Login(t.Context(), true, func(context.Context) (string, error) { t.Fatal("mismatch prompted for a key"); return "", nil }, nil); err == nil {
		t.Fatal("configuration mismatch replaced authority")
	}

	r := httptest.NewRequest("GET", "https://example.com", nil)
	if err := changed.Authenticate(r); err == nil || r.Header.Get("Authorization") != "" {
		t.Fatal("rebound credentials were used")
	}

	if err := profile.Authenticate(r); err != nil || r.Header.Get("Authorization") != "Bearer private-key" {
		t.Fatal("original binding was damaged")
	}
}

func TestKeySetupDoesNotOverwriteConcurrentAuthority(t *testing.T) {
	for _, replace := range []bool{false, true} {
		for _, change := range []string{"login", "logout"} {
			t.Run(fmt.Sprintf("replace=%t/%s", replace, change), func(t *testing.T) {
				store := &memoryStore{}

				profile, err := auth.NewKeyProfile(store, "Authorization", "")
				if err != nil {
					t.Fatal(err)
				}

				if replace {
					if _, err := profile.Login(t.Context(), false, func(context.Context) (string, error) { return "original", nil }, nil); err != nil {
						t.Fatal(err)
					}
				}

				_, err = profile.Login(t.Context(), replace, func(context.Context) (string, error) {
					if change == "login" {
						if _, err := profile.Login(t.Context(), true, func(context.Context) (string, error) { return "newer", nil }, nil); err != nil {
							t.Fatal(err)
						}
					} else {
						if err := credentials.Delete(t.Context(), store); err != nil {
							t.Fatal(err)
						}
					}

					return "older-candidate", nil
				}, nil)
				// Deleting an already absent record changes no effective authority.
				if !replace && change == "logout" {
					return
				}

				if !errors.Is(err, auth.ErrUnavailable) {
					t.Fatal("concurrent change was overwritten", err)
				}

				r := httptest.NewRequest("GET", "https://example.com", nil)

				err = profile.Authenticate(r)
				if change == "login" && (err != nil || r.Header.Get("Authorization") != "Bearer newer") {
					t.Fatal("newer credential lost", err)
				}

				if change == "logout" && !errors.Is(err, auth.ErrLoginRequired) {
					t.Fatal("logout authority resurrected", err)
				}
			})
		}
	}
}

func TestGatewayClientAuthorityBoundary(t *testing.T) {
	var calls atomic.Int32

	gateway := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)

		if r.Header.Get("Authorization") != "Bearer alloy-secret" || r.Header.Get("Cookie") != "" {
			t.Error("client authority not replaced")
		}
	}))
	defer gateway.Close()

	conn := service.NewConnection(gateway.URL+"/alloy/http/api/http/", "alloy-secret")
	for _, value := range []string{
		gateway.URL + "/alloy/http/other/http/data",
		gateway.URL + "/alloy/http/api/http/../admin",
		gateway.URL + "/alloy/http/api/http/%2e%2e/admin",
		gateway.URL + "/alloy/http/api/http/%252e%252e/admin",
		gateway.URL + "/alloy/http/api/http/a%2fb",
		gateway.URL + "/alloy/http/api/httpish/data",
		"https://outside.example.com/alloy/http/api/http/data",
		strings.Replace(gateway.URL, "://", "://user@", 1) + "/alloy/http/api/http/data",
	} {
		r, _ := http.NewRequestWithContext(t.Context(), "GET", value, nil)
		if _, err := conn.HTTPClient().Do(r); err == nil {
			t.Errorf("outside/ambiguous URL accepted: %s", value)
		}
	}

	if calls.Load() != 0 {
		t.Fatal("out-of-bound request reached a server")
	}

	r, _ := http.NewRequestWithContext(t.Context(), "GET", conn.BaseURL()+"rollouts", nil)

	r.Host = "foreign.example.com"
	if _, err := conn.HTTPClient().Do(r); err == nil {
		t.Fatal("overridden Host accepted")
	}

	r.Host = ""
	r.Header.Set("Cookie", "ambient=yes")
	r.Header.Set("Authorization", "Bearer unwanted")

	resp, err := conn.HTTPClient().Do(r)
	if err != nil {
		t.Fatal(err)
	}

	_ = resp.Body.Close()

	if calls.Load() != 1 || r.Header.Get("Authorization") != "Bearer unwanted" {
		t.Fatal("request mutation or forwarding failed")
	}
}

func oauthConfig(endpoint string) auth.OAuthProfileConfig {
	return auth.OAuthProfileConfig{AuthorizationURL: endpoint + "/authorize", TokenURL: endpoint + "/token", ClientID: "registered-client", RedirectURL: "http://127.0.0.1:19999/callback", Resource: "https://api.example.com", Scopes: []string{"deployments.read"}}
}

func seedOAuth(t *testing.T, store *memoryStore, config auth.OAuthProfileConfig) {
	t.Helper()

	data, err := json.Marshal(struct {
		AuthorizationURL string        `json:"authorization_url"`
		TokenURL         string        `json:"token_url"`
		Token            *oauth2.Token `json:"token"`
	}{config.AuthorizationURL, config.TokenURL, &oauth2.Token{AccessToken: "expired", TokenType: "Bearer", RefreshToken: "refresh-one", Expiry: time.Now().Add(-time.Hour)}})
	if err != nil {
		t.Fatal(err)
	}

	if err := store.WithRecord(t.Context(), func(r credentials.Record) error { return r.Save(data) }); err != nil {
		t.Fatal(err)
	}
}

func TestGenericOAuthCoordinatedRefresh(t *testing.T) {
	var refreshes atomic.Int32

	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		refreshes.Add(1)

		if err := r.ParseForm(); err != nil {
			t.Error(err)
		}

		if r.Form.Get("grant_type") != "refresh_token" || r.Form.Get("refresh_token") != "refresh-one" || r.Form.Get("resource") != "https://api.example.com" {
			t.Error("refresh parameters lost")
		}

		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"access_token":"renewed","refresh_token":"refresh-two","token_type":"Bearer","expires_in":3600,"scope":"deployments.read"}`)
	}))
	defer upstream.Close()

	config := oauthConfig(upstream.URL)
	store := &memoryStore{}
	seedOAuth(t, store, config)

	manager, err := auth.NewOAuthProfile(config, store)
	if err != nil {
		t.Fatal(err)
	}

	if state, err := manager.Inspect(t.Context()); err != nil || state != "renewal_required" || refreshes.Load() != 0 {
		t.Fatal("inspection performed renewal or lost state")
	}

	var wg sync.WaitGroup
	for range 12 {
		wg.Add(1)

		go func() {
			defer wg.Done()

			r := httptest.NewRequest("GET", "https://api.example.com/rollouts", nil)
			if err := manager.Authenticate(r); err != nil || r.Header.Get("Authorization") != "Bearer renewed" {
				t.Error("coordinated authentication failed")
			}
		}()
	}

	wg.Wait()

	if refreshes.Load() != 1 {
		t.Fatalf("refresh raced: %d calls", refreshes.Load())
	}

	if !bytes.Contains(store.data, []byte("refresh-two")) {
		t.Fatal("rotated refresh authority not persisted")
	}
}

func TestGenericOAuthFailurePreservesAuthority(t *testing.T) {
	for _, tc := range []struct {
		name     string
		status   int
		body     string
		terminal bool
	}{
		{"transient", 503, `{"error":"temporarily_unavailable"}`, false},
		{"malformed", 200, `{"access_token":"malformed"}`, false},
		{"scope-loss", 200, `{"access_token":"new","token_type":"Bearer","expires_in":3600,"scope":"other"}`, false},
		{"revoked", 400, `{"error":"invalid_grant"}`, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Content-Type", "application/json")
				w.WriteHeader(tc.status)
				_, _ = io.WriteString(w, tc.body)
			}))
			defer upstream.Close()

			config := oauthConfig(upstream.URL)
			store := &memoryStore{}
			seedOAuth(t, store, config)
			previous := append([]byte(nil), store.data...)
			manager, _ := auth.NewOAuthProfile(config, store)

			err := manager.Check(t.Context())
			if err == nil {
				t.Fatal("invalid authority accepted")
			}

			if tc.terminal {
				if !errors.Is(err, auth.ErrLoginRequired) || bytes.Contains(store.data, []byte("refresh-one")) || !bytes.Contains(store.data, []byte("token_url")) {
					t.Fatal("terminal failure did not retain registration and clear token authority")
				}
			} else if !bytes.Equal(previous, store.data) {
				t.Fatal("transient failure damaged saved authority")
			}
		})
	}
}

func TestGenericOAuthPKCELoginAndReuse(t *testing.T) {
	callback, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}

	redirectURL := "http://" + callback.Addr().String() + "/callback"
	_ = callback.Close()

	var (
		challenge string
		exchanges atomic.Int32
	)

	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		exchanges.Add(1)

		_ = r.ParseForm()

		proof := sha256.Sum256([]byte(r.Form.Get("code_verifier")))
		if base64.RawURLEncoding.EncodeToString(proof[:]) != challenge || r.Form.Get("client_secret") != "" || r.Form.Get("code") != "approved-code" {
			t.Error("PKCE/public-client exchange invalid")
		}

		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"access_token":"authorized","refresh_token":"refresh-one","token_type":"Bearer","expires_in":3600}`)
	}))
	defer upstream.Close()

	config := oauthConfig(upstream.URL)
	config.RedirectURL = redirectURL

	manager, err := auth.NewOAuthProfile(config, &memoryStore{})
	if err != nil {
		t.Fatal(err)
	}

	opens := 0

	open := func(ctx context.Context, link string) error {
		opens++
		u, _ := url.Parse(link)

		challenge = u.Query().Get("code_challenge")
		if challenge == "" || u.Query().Get("code_challenge_method") != "S256" || u.Query().Get("resource") != config.Resource {
			t.Error("authorization parameters missing")
		}

		for _, state := range []string{"wrong-state", u.Query().Get("state")} {
			r, _ := http.NewRequestWithContext(ctx, "GET", redirectURL+"?code=approved-code&state="+url.QueryEscape(state), nil)

			resp, err := auth.Client(time.Second).Do(r)
			if err != nil {
				return err
			}

			_ = resp.Body.Close()
			if state == "wrong-state" && resp.StatusCode != 400 {
				t.Error("unbound OAuth callback accepted")
			}
		}

		return nil
	}
	if err := manager.Login(t.Context(), false, open); err != nil {
		t.Fatal(err)
	}

	if err := manager.Login(t.Context(), false, open); err != nil || opens != 1 || exchanges.Load() != 1 {
		t.Fatalf("valid login not reused: %v", err)
	}
}

func TestGenericOAuthApprovedDiscovery(t *testing.T) {
	var (
		calls    atomic.Int32
		endpoint string
	)

	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)

		if r.URL.Path != "/.well-known/oauth-authorization-server" {
			t.Error("wrong discovery path")
		}

		_, _ = fmt.Fprintf(w, `{"issuer":%q,"authorization_endpoint":%q,"token_endpoint":%q,"code_challenge_methods_supported":["S256"],"response_types_supported":["code"]}`, endpoint, endpoint+"/authorize", "https://unapproved.example.com/token")
	}))
	defer upstream.Close()

	endpoint = upstream.URL
	config := oauthConfig(endpoint)
	config.AuthorizationURL, config.TokenURL = "", ""
	config.Issuer = endpoint

	manager, err := auth.NewOAuthProfile(config, &memoryStore{})
	if err != nil {
		t.Fatal(err)
	}

	if _, err := manager.Inspect(t.Context()); err != nil || calls.Load() != 0 {
		t.Fatal("inspection did discovery")
	}

	if err := manager.Login(t.Context(), false, func(context.Context, string) error {
		t.Fatal("unapproved issuer endpoints reached browser")
		return nil
	}); err == nil || calls.Load() != 1 {
		t.Fatal("discovered endpoint escaped approved issuer")
	}
}
