package siwc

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
	"io"
	"net/http"
	"net/url"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"alloy/credentials"

	"github.com/coreos/go-oidc/v3/oidc"
)

func TestLoginRefreshAndLogout(t *testing.T) {
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}

	store := &memoryRecord{}

	driver, err := New(Endpoint, store)
	if err != nil {
		t.Fatal(err)
	}

	driver.keys = &oidc.StaticKeySet{PublicKeys: []crypto.PublicKey{&key.PublicKey}}

	var authorization url.Values

	subject := "subject"
	refreshes := 0
	codes := 0
	grant := strings.Join(requestedScopes, " ")
	driver.client.Transport = transportFunc(func(r *http.Request) (*http.Response, error) {
		if r.Method != http.MethodPost || r.URL.String() != tokenURL {
			t.Fatalf("unexpected token request to %s", r.URL)
		}

		if err := r.ParseForm(); err != nil {
			t.Fatal(err)
		}

		if r.Form.Get("client_id") != "oaiapp_test" || r.Form.Get("resource") != Endpoint || r.Form.Has("client_secret") {
			t.Fatal("incorrect public client or resource")
		}

		reply := map[string]any{"token_type": "Bearer", "expires_in": 3600}

		switch r.Form.Get("grant_type") {
		case "authorization_code":
			codes++

			challenge := sha256.Sum256([]byte(r.Form.Get("code_verifier")))
			if r.Form.Get("code") != "test-code" || r.Form.Get("redirect_uri") != authorization.Get("redirect_uri") ||
				base64.RawURLEncoding.EncodeToString(challenge[:]) != authorization.Get("code_challenge") {
				t.Fatal("code exchange was not bound to the authorization request")
			}

			reply["id_token"] = signedIDToken(t, key, subject, authorization.Get("nonce"))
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

		return &http.Response{StatusCode: http.StatusOK, Header: http.Header{"Content-Type": {"application/json"}}, Body: io.NopCloser(bytes.NewReader(body))}, nil
	})

	var host string

	open := func(ctx context.Context, link string) error {
		target, err := url.Parse(link)
		if err != nil {
			return err
		}

		authorization = target.Query()
		if authorization.Get("code_challenge_method") != "S256" || authorization.Get("resource") != Endpoint {
			t.Fatal("expected PKCE and OpenAI resource")
		}

		callback, err := url.Parse(authorization.Get("redirect_uri"))
		if err != nil || callback.Hostname() != "127.0.0.1" || callback.Path != callbackPath {
			t.Fatal("incorrect loopback callback")
		}

		values := url.Values{"code": {"test-code"}, "state": {authorization.Get("state")}}
		if host == "" {
			host = authorization.Get("ext_agent_host_id")
			if host == "" || authorization.Get("client_id") != initialClient || authorization.Get("agent_name_hint") != "Alloy" {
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

	if err := driver.Login(t.Context(), false, open); err != nil {
		t.Fatal(err)
	}

	for _, address := range []string{"https://example.com/v1/models", Endpoint + "/files"} {
		r, err := http.NewRequestWithContext(t.Context(), http.MethodGet, address, nil)
		if err != nil {
			t.Fatal(err)
		}

		if err := driver.Authenticate(r); err == nil || r.Header.Get("Authorization") != "" {
			t.Fatal("unexpected authentication outside SIWC operations")
		}
	}

	if err := store.WithRecord(t.Context(), func(record credentials.Record) error {
		saved, _, err := load(record)
		if err != nil {
			return err
		}

		saved.Token.Expiry = time.Now().Add(-time.Minute)
		return save(record, saved)
	}); err != nil {
		t.Fatal(err)
	}

	if state, err := driver.Inspect(t.Context()); err != nil || state != "renewal_required" || refreshes != 0 {
		t.Fatal(state, err, refreshes)
	}

	var concurrent sync.WaitGroup

	for range 3 {
		concurrent.Go(func() {
			request, err := http.NewRequestWithContext(t.Context(), http.MethodGet, Endpoint+"/models", nil)
			if err != nil {
				t.Error(err)
				return
			}

			if err := driver.Authenticate(request); err != nil || request.Header.Get("Authorization") != "Bearer rotated-access" {
				t.Errorf("rotated token was not used: %v", err)
			}
		})
	}

	concurrent.Wait()

	if refreshes != 1 {
		t.Fatalf("refresh count = %d", refreshes)
	}

	subject = "different-account"

	if err := driver.Login(t.Context(), true, open); err == nil {
		t.Fatal("reauthorization replaced a different account")
	}

	if value, err := driver.CurrentBearerCredential(t.Context()); err != nil || value != "Bearer rotated-access" {
		t.Fatal("failed replacement lost existing authority")
	}

	if err := driver.Logout(t.Context()); err != nil {
		t.Fatal(err)
	}

	if state, err := driver.Inspect(t.Context()); err != nil || state != "setup_required" {
		t.Fatal(state, err)
	}

	subject = "subject"
	grant = "openid email"

	if err := driver.Login(t.Context(), false, open); err == nil || authorization.Has("id_token_hint") {
		t.Fatal("login after logout must omit the hint and require plan permission")
	}

	if _, err := driver.CurrentBearerCredential(t.Context()); err == nil {
		t.Fatal("identity-only grant provided a bearer credential")
	}

	grant = strings.Join(requestedScopes, " ")

	if err := driver.Login(t.Context(), false, open); err != nil || codes != 4 {
		t.Fatal(err, codes)
	}
}

func signedIDToken(t *testing.T, key *rsa.PrivateKey, subject, nonce string) string {
	t.Helper()

	payload, err := json.Marshal(map[string]any{
		"iss": issuer, "aud": "oaiapp_test", "sub": subject,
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

type transportFunc func(*http.Request) (*http.Response, error)

func (f transportFunc) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

type memoryRecord struct {
	mu   sync.Mutex
	data []byte
}

func (r *memoryRecord) WithRecord(_ context.Context, work func(credentials.Record) error) error {
	r.mu.Lock()
	defer r.mu.Unlock()

	return work(r)
}

func (r *memoryRecord) Load() ([]byte, error) {
	if r.data == nil {
		return nil, os.ErrNotExist
	}

	return bytes.Clone(r.data), nil
}

func (r *memoryRecord) Save(data []byte) error {
	r.data = bytes.Clone(data)

	return nil
}
