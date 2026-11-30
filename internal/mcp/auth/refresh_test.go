package auth

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"golang.org/x/oauth2"
)

func TestRefreshExpirySemantics(t *testing.T) {
	for _, test := range []struct {
		name      string
		expiry    string
		wantError bool
	}{
		{"omitted", "", false},
		{"positive", `,"expires_in":3600`, false},
		{"zero", `,"expires_in":0`, true},
		{"negative", `,"expires_in":-1`, true},
		{"unbounded", `,"expires_in":9223372036854775807`, true},
	} {
		t.Run(test.name, func(t *testing.T) {
			remote := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path != "/token" {
					t.Error("unexpected refresh target")
				}

				w.Header().Set("Content-Type", "application/json")
				_, _ = w.Write([]byte(`{"access_token":"new-access","refresh_token":"rotated","token_type":"Bearer"` + test.expiry + `}`))
			}))
			defer remote.Close()

			saved := savedConnection{
				Resource: remote.URL + "/mcp", Issuer: remote.URL,
				Config: oauth2.Config{ClientID: "registered", RedirectURL: "http://127.0.0.1:54321/oauth/callback",
					Endpoint: oauth2.Endpoint{AuthURL: remote.URL + "/authorize", TokenURL: remote.URL + "/token", AuthStyle: oauth2.AuthStyleInParams}},
				Token: &oauth2.Token{AccessToken: "expired", RefreshToken: "old-refresh", TokenType: "Bearer", Expiry: time.Now().Add(-time.Hour)},
			}

			data, err := json.Marshal(saved)
			if err != nil {
				t.Fatal(err)
			}

			store := &memoryStore{data: data}

			manager, err := New(Config{URL: saved.Resource, Store: store})
			if err != nil {
				t.Fatal(err)
			}

			request, _ := http.NewRequestWithContext(context.Background(), "POST", saved.Resource, nil)

			err = manager.Authenticate(request)
			if test.wantError {
				if err == nil || request.Header.Get("Authorization") != "" {
					t.Fatal("unusable refresh token was admitted")
				}

				if !bytes.Equal(data, store.data) {
					t.Fatal("invalid refresh replaced the saved token")
				}

				return
			}

			if err != nil {
				t.Fatal(err)
			}

			if request.Header.Get("Authorization") != "Bearer new-access" {
				t.Fatal("valid refresh was not used")
			}

			if err := json.Unmarshal(store.data, &saved); err != nil {
				t.Fatal(err)
			}

			if test.expiry == "" && !saved.Token.Expiry.IsZero() {
				t.Fatal("invented expiry for an upstream that omitted it")
			}

			if test.expiry != "" && saved.Token.Expiry.IsZero() {
				t.Fatal("explicit expiry was discarded")
			}
		})
	}
}

func TestFreshTokenExpirySemantics(t *testing.T) {
	for _, value := range []any{float64(0), int64(-1), "0", "invalid", float64(9223372036854775807)} {
		token := (&oauth2.Token{AccessToken: "access", TokenType: "Bearer"}).WithExtra(map[string]any{"expires_in": value})
		if validFreshToken(token) {
			t.Errorf("accepted invalid explicit lifetime %v", value)
		}
	}

	for _, value := range []any{nil, float64(3600), int64(3600), "3600", float64(366 * 24 * 60 * 60)} {
		token := (&oauth2.Token{AccessToken: "access", TokenType: "Bearer"}).WithExtra(map[string]any{"expires_in": value})
		if !validFreshToken(token) {
			t.Errorf("rejected valid lifetime %v", value)
		}
	}
}
