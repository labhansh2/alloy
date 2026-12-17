package http

import (
	"bytes"
	"context"
	"crypto"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"alloy/credentials"

	"github.com/coreos/go-oidc/v3/oidc"
)

func siwcPolicyConfig(endpoint string) OAuthProfileConfig {
	const resource = "https://api.openai.com/v1"

	return OAuthProfileConfig{
		Issuer:           endpoint,
		AuthorizationURL: endpoint + "/authorize",
		TokenURL:         endpoint + "/token",
		Resource:         resource,
		Scopes:           []string{"openid", "profile", "email", "offline_access", "resource.invoke", "chatgpt.tokens.use.direct"},
		Policy: &OAuthPolicy{
			Method: "openai_siwc",
			Dynamic: &OAuthDynamicClient{
				CallbackPath:    "/auth/callback",
				InitialClientID: "dynamic_agent_client",
				AgentHintParam:  "agent_name_hint",
				AgentHint:       "Alloy",
			},
			Identity: &OAuthIdentity{
				JWKSURL:     endpoint + "/.well-known/jwks.json",
				HostIDParam: "ext_agent_host_id",
			},
			RequiredScopes: []string{"resource.invoke", "chatgpt.tokens.use.direct"},
			Token: OAuthTokenPolicy{
				MaxLifetime:          time.Hour,
				RequireExpiry:        true,
				RequireRefreshToken:  true,
				RequireRotation:      true,
				RequireScopeResponse: true,
			},
			AllowedRequests: []OAuthRequest{
				{Method: "GET", Path: "/v1/models"},
				{Method: "POST", Path: "/v1/responses"},
			},
			RetainRegistration: true,
		},
	}
}

func TestOAuthPolicySIWCLoginRefreshAndLogout(t *testing.T) {
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}

	var (
		endpoint string
		authMu   sync.Mutex
		authReq  url.Values
	)

	subject := "subject"
	refreshes := 0
	codes := 0
	grant := strings.Join(siwcPolicyConfig("").Scopes, " ")

	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/.well-known/jwks.json" {
			t.Error("static key set did not override remote JWKS")
			w.WriteHeader(http.StatusInternalServerError)

			return
		}

		if r.Method != http.MethodPost || r.URL.Path != "/token" {
			t.Fatalf("unexpected token request to %s", r.URL)
		}

		if err := r.ParseForm(); err != nil {
			t.Fatal(err)
		}

		if r.Form.Get("client_id") != "oaiapp_test" || r.Form.Get("resource") != "https://api.openai.com/v1" || r.Form.Has("client_secret") {
			t.Fatal("incorrect public client or resource")
		}

		reply := map[string]any{"token_type": "Bearer", "expires_in": 3600}

		switch r.Form.Get("grant_type") {
		case "authorization_code":
			codes++

			authMu.Lock()

			authorization := authReq

			authMu.Unlock()

			challenge := sha256.Sum256([]byte(r.Form.Get("code_verifier")))
			if r.Form.Get("code") != "test-code" || r.Form.Get("redirect_uri") != authorization.Get("redirect_uri") ||
				base64.RawURLEncoding.EncodeToString(challenge[:]) != authorization.Get("code_challenge") {
				t.Fatal("code exchange was not bound to the authorization request")
			}

			reply["id_token"] = signedPolicyIDToken(t, key, endpoint, "oaiapp_test", subject, authorization.Get("nonce"))
			reply["scope"] = grant
			reply["access_token"] = "original-access"
			reply["refresh_token"] = "original-refresh"
		case "refresh_token":
			refreshes++

			if r.Form.Get("refresh_token") != "original-refresh" || r.Form.Has("scope") {
				t.Fatal("incorrect refresh form")
			}

			reply["access_token"] = "rotated-access"
			reply["refresh_token"] = "rotated-refresh"
		default:
			t.Fatal("unexpected grant")
		}

		body, err := json.Marshal(reply)
		if err != nil {
			t.Fatal(err)
		}

		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write(body)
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

	var (
		authorization url.Values
		host          string
	)

	open := func(ctx context.Context, link string) error {
		target, err := url.Parse(link)
		if err != nil {
			return err
		}

		authorization = target.Query()

		authMu.Lock()

		authReq = authorization

		authMu.Unlock()

		if authorization.Get("code_challenge_method") != "S256" || authorization.Get("resource") != "https://api.openai.com/v1" {
			t.Fatal("expected PKCE and configured resource")
		}

		callback, err := url.Parse(authorization.Get("redirect_uri"))
		if err != nil || callback.Hostname() != "127.0.0.1" || callback.Path != "/auth/callback" {
			t.Fatal("incorrect loopback callback")
		}

		values := url.Values{"code": {"test-code"}, "state": {authorization.Get("state")}}
		if host == "" {
			host = authorization.Get("ext_agent_host_id")
			if host == "" || authorization.Get("client_id") != "dynamic_agent_client" || authorization.Get("agent_name_hint") != "Alloy" {
				t.Fatal("missing dynamic registration parameters")
			}

			values.Set("client_id", "oaiapp_test")
		} else if host != authorization.Get("ext_agent_host_id") || authorization.Get("client_id") != "oaiapp_test" || authorization.Has("agent_name_hint") {
			t.Fatal("returning sign-in did not reuse the registration")
		}

		callback.RawQuery = values.Encode()

		request, err := http.NewRequestWithContext(ctx, http.MethodGet, callback.String(), nil)
		if err != nil {
			return err
		}

		response, err := http.DefaultClient.Do(request)
		if err != nil {
			return err
		}
		defer response.Body.Close()

		if response.StatusCode != http.StatusOK {
			return fmt.Errorf("callback returned %d", response.StatusCode)
		}

		return nil
	}

	if err := manager.Login(t.Context(), false, open); err != nil {
		t.Fatal(err)
	}

	for _, tc := range []struct {
		method string
		url    string
	}{
		{http.MethodGet, "https://example.com/v1/models"},
		{http.MethodGet, config.Resource + "/files"},
		{http.MethodPost, config.Resource + "/models"},
		{http.MethodGet, config.Resource + "/responses"},
	} {
		r, err := http.NewRequestWithContext(t.Context(), tc.method, tc.url, nil)
		if err != nil {
			t.Fatal(err)
		}

		if err := manager.Authenticate(r); err == nil || r.Header.Get("Authorization") != "" {
			t.Fatal("unexpected authentication outside policy operations")
		}
	}

	if err := store.WithRecord(t.Context(), func(record credentials.Record) error {
		saved, _, err := manager.load(record)
		if err != nil {
			return err
		}

		saved.Token.Expiry = time.Now().Add(-time.Minute)
		return saveOAuthProfile(record, saved)
	}); err != nil {
		t.Fatal(err)
	}

	if state, err := manager.Inspect(t.Context()); err != nil || state != "renewal_required" || refreshes != 0 {
		t.Fatal(state, err, refreshes)
	}

	var concurrent sync.WaitGroup

	for range 3 {
		concurrent.Go(func() {
			request, err := http.NewRequestWithContext(t.Context(), http.MethodGet, config.Resource+"/models", nil)
			if err != nil {
				t.Error(err)
				return
			}

			if err := manager.Authenticate(request); err != nil || request.Header.Get("Authorization") != "Bearer rotated-access" {
				t.Errorf("rotated token was not used: %v", err)
			}
		})
	}

	concurrent.Wait()

	if refreshes != 1 {
		t.Fatalf("refresh count = %d", refreshes)
	}

	subject = "different-account"

	if err := manager.Login(t.Context(), true, open); err == nil {
		t.Fatal("reauthorization replaced a different account")
	}

	if value, err := manager.CurrentCredential(t.Context()); err != nil || value != "Bearer rotated-access" {
		t.Fatal("failed replacement lost existing authority")
	}

	if err := manager.Logout(t.Context()); err != nil {
		t.Fatal(err)
	}

	if state, err := manager.Inspect(t.Context()); err != nil || state != "setup_required" {
		t.Fatal(state, err)
	}

	var retained oauthProfileRecord

	if err := store.WithRecord(t.Context(), func(record credentials.Record) error {
		saved, _, err := manager.load(record)
		retained = saved
		return err
	}); err != nil {
		t.Fatal(err)
	}

	if retained.HostID == "" || retained.ClientID != "oaiapp_test" || retained.Subject != "subject" ||
		retained.IDToken != "" || retained.Scope != "" || retained.Token != nil || retained.Logouts != 1 {
		t.Fatalf("logout did not retain registration metadata: %+v", retained)
	}

	subject = "subject"
	grant = "openid email"

	if err := manager.Login(t.Context(), false, open); err == nil || authorization.Has("id_token_hint") {
		t.Fatal("login after logout must omit the hint and require plan permission")
	}

	if _, err := manager.CurrentCredential(t.Context()); err == nil {
		t.Fatal("identity-only grant provided a bearer credential")
	}

	grant = strings.Join(config.Scopes, " ")

	if err := manager.Login(t.Context(), false, open); err != nil || codes != 4 {
		t.Fatal(err, codes)
	}
}

func signedPolicyIDToken(t *testing.T, key *rsa.PrivateKey, issuer, audience, subject, nonce string) string {
	t.Helper()

	payload, err := json.Marshal(map[string]any{
		"iss": issuer, "aud": audience, "sub": subject,
		"exp": time.Now().Add(time.Hour).Unix(), "nonce": nonce,
	})
	if err != nil {
		t.Fatal(err)
	}

	encode := base64.RawURLEncoding.EncodeToString
	content := encode([]byte(`{"alg":"RS256"}`)) + "." + encode(payload)
	digest := sha256.Sum256([]byte(content))

	signature, err := rsa.SignPKCS1v15(rand.Reader, key, crypto.SHA256, digest[:])
	if err != nil {
		t.Fatal(err)
	}

	return content + "." + encode(signature)
}

type policyMemoryRecord struct {
	mu   sync.Mutex
	data []byte
}

func (r *policyMemoryRecord) WithRecord(_ context.Context, work func(credentials.Record) error) error {
	r.mu.Lock()
	defer r.mu.Unlock()

	return work(r)
}

func (r *policyMemoryRecord) Load() ([]byte, error) {
	if r.data == nil {
		return nil, os.ErrNotExist
	}

	return bytes.Clone(r.data), nil
}

func (r *policyMemoryRecord) Save(data []byte) error {
	r.data = bytes.Clone(data)

	return nil
}
