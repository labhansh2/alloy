package http

import (
	"context"
	"errors"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"
)

func TestCallbackBoundariesAndSingleUse(t *testing.T) {
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()

	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()

	values, err := Authorize(ctx, listener, "/callback", "expected", func(ctx context.Context) {
		for _, test := range []struct {
			query, host string
			status      int
		}{
			{"state=wrong&code=secret", "", 400},
			{"state=expected&state=expected&code=secret", "", 400},
			{"state=expected&code=secret", "evil.invalid", 400},
			{"state=expected&code=secret", "", 200},
			{"state=expected&code=second", "", 400},
		} {
			r, _ := http.NewRequestWithContext(ctx, "GET", "http://"+listener.Addr().String()+"/callback?"+test.query, nil)
			if test.host != "" {
				r.Host = test.host
			}

			response, err := http.DefaultClient.Do(r)
			if err != nil {
				t.Error(err)
				return
			}

			body, _ := io.ReadAll(response.Body)
			response.Body.Close()

			if response.StatusCode != test.status || strings.Contains(string(body), "secret") || response.Header.Get("Cache-Control") != "no-store" {
				t.Errorf("callback status/security mismatch: %d", response.StatusCode)
			}
		}
	}, func(q url.Values) error { return nil })
	if err != nil || values.Get("code") != "secret" {
		t.Fatalf("callback failed: %v", err)
	}

	if conn, err := net.DialTimeout("tcp", listener.Addr().String(), time.Second); err == nil {
		conn.Close()
		t.Fatal("callback listener survived completion")
	}
}

func TestRefreshClassifiesFailuresAndRetainsRotation(t *testing.T) {
	for _, test := range []struct {
		name, body string
		status     int
		want       error
	}{
		{"rotation omitted", `{"access_token":"new","token_type":"Bearer","expires_in":3600}`, 200, nil},
		{"revoked", `{"error":"invalid_grant","error_description":"secret"}`, 400, ErrLoginRequired},
		{"outage", `{"error":"invalid_grant"}`, 503, ErrUnavailable},
		{"bad json", `secret`, 200, ErrUnavailable},
		{"zero lifetime", `{"access_token":"new","token_type":"Bearer","expires_in":0}`, 200, ErrUnavailable},
		{"overflow", `{"access_token":"new","token_type":"Bearer","expires_in":9223372036854775807}`, 200, ErrUnavailable},
		{"oversize", strings.Repeat("x", (1<<20)+1), 200, ErrUnavailable},
	} {
		t.Run(test.name, func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				_ = r.ParseForm()
				if r.Form.Get("refresh_token") != "old" || r.Form.Get("resource") != "resource" {
					t.Error("lost binding")
				}

				w.WriteHeader(test.status)
				_, _ = io.WriteString(w, test.body)
			}))
			defer server.Close()

			renewed, err := Refresh(context.Background(), server.Client(), server.URL, "client", "resource", "old", RefreshPolicy{})
			if !errors.Is(err, test.want) {
				t.Fatalf("got %v want %v", err, test.want)
			}

			if err == nil && renewed.Token.RefreshToken != "old" {
				t.Fatal("lost refresh token")
			}

			if err != nil && strings.Contains(err.Error(), "secret") {
				t.Fatal("leaked response")
			}
		})
	}
}
