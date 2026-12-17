package server_test

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	"alloy/provider/custom"
	"alloy/server"
	"alloy/service"
)

func TestVerificationIsExplicitAndCredentialBound(t *testing.T) {
	var (
		calls atomic.Int32
		code  atomic.Int32
	)

	code.Store(http.StatusOK)

	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)

		if r.URL.Path != "/v1/models" || r.Header.Get("Authorization") != "Bearer active-key" || r.Header.Get("X-Feature") != "on" {
			t.Error("probe did not use shared request/auth policy")
		}

		w.WriteHeader(int(code.Load()))
	}))
	defer upstream.Close()

	t.Setenv("TEST_VERIFY_KEY", "active-key")

	srv := server.New()
	if err := srv.AddProvider("api", custom.Provider(service.HTTP{BaseURL: upstream.URL + "/v1", Auth: service.APIKey{Header: "Authorization", Source: service.Environment("TEST_VERIFY_KEY")}, Request: service.RequestPolicy{SetHeaders: map[string]string{"X-Feature": "on"}}, Verify: &service.Verification{Path: "models"}})); err != nil {
		t.Fatal(err)
	}

	status, err := srv.AuthStatus(t.Context(), "provider/api")
	if err != nil || status.Verification.State != "unknown" || calls.Load() != 0 {
		t.Fatal("inspection performed I/O", status, err)
	}

	for _, test := range []struct {
		code  int
		state string
	}{{200, "verified"}, {401, "rejected"}, {403, "forbidden"}, {402, "unavailable"}, {429, "unavailable"}, {500, "unavailable"}} {
		code.Store(int32(test.code))

		result, err := srv.VerifyAuth(t.Context(), "provider/api")
		if result.State != test.state || result.StatusCode != test.code || result.CheckedAt.IsZero() || (err == nil) != (test.state == "verified") {
			t.Fatal(result, err)
		}
	}

	before := calls.Load()

	t.Setenv("TEST_VERIFY_KEY", "rotated-key")

	status, err = srv.AuthStatus(t.Context(), "provider/api")
	if err != nil || status.Verification.State != "stale" || calls.Load() != before {
		t.Fatal("rotated credential retained evidence or inspection probed", status, err)
	}
}

func TestCandidateFailureDoesNotReplaceCredentialOrEvidence(t *testing.T) {
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer good-key" {
			w.WriteHeader(http.StatusUnauthorized)
		}
	}))
	defer upstream.Close()

	srv := server.New(server.WithCredentialStore("http/api", &authMemoryStore{}))
	if err := srv.AddHTTP("api", service.HTTP{BaseURL: upstream.URL, Auth: service.APIKey{Header: "Authorization"}, Verify: &service.Verification{Path: "check"}}); err != nil {
		t.Fatal(err)
	}

	login := func(key string) error {
		return srv.LoginAuth(t.Context(), service.LoginOptions{Replace: true, ReadSecret: func(context.Context) (string, error) { return key, nil }}, "http/api")
	}
	if err := login("good-key"); err != nil {
		t.Fatal(err)
	}

	before, err := srv.AuthStatus(t.Context(), "http/api")
	if err != nil || before.Verification.State != "verified" {
		t.Fatal(before, err)
	}

	if err := login("bad-key"); !errors.Is(err, service.ErrVerificationFailed) {
		t.Fatal(err)
	}

	after, err := srv.AuthStatus(t.Context(), "http/api")
	if err != nil || *after.Verification != *before.Verification {
		t.Fatal("failed candidate changed active evidence", before, after, err)
	}

	if result, err := srv.VerifyAuth(t.Context(), "http/api"); err != nil || result.State != "verified" {
		t.Fatal("failed candidate changed saved key", result, err)
	}
}

func TestPassiveRejectionUsesRequestCredential(t *testing.T) {
	entered, release := make(chan struct{}), make(chan struct{})

	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		close(entered)
		<-release
		w.WriteHeader(http.StatusUnauthorized)
	}))
	defer upstream.Close()

	t.Setenv("TEST_PASSIVE_KEY", "old-key")

	srv := server.New()
	if err := srv.AddHTTP("api", service.HTTP{BaseURL: upstream.URL, Auth: service.APIKey{Header: "Authorization", Source: service.Environment("TEST_PASSIVE_KEY")}}); err != nil {
		t.Fatal(err)
	}

	token := strings.Repeat("v", 32)
	if err := srv.AddClient("client", server.Client{Token: token, HTTP: []string{"api"}}); err != nil {
		t.Fatal(err)
	}

	conn, err := httpNode(t, runHTTPServer(t, srv), token).HTTP(t.Context(), "api")
	if err != nil {
		t.Fatal(err)
	}

	done := make(chan error, 1)

	go func() {
		r, _ := http.NewRequestWithContext(t.Context(), "GET", conn.BaseURL()+"data", nil)

		response, err := conn.HTTPClient().Do(r)
		if err == nil {
			response.Body.Close()
		}

		done <- err
	}()

	select {
	case <-entered:
	case <-t.Context().Done():
		t.Fatal("request did not arrive")
	}

	t.Setenv("TEST_PASSIVE_KEY", "new-key")
	close(release)

	if err := <-done; err != nil {
		t.Fatal(err)
	}

	status, err := srv.AuthStatus(t.Context(), "http/api")
	if err != nil || status.Verification.State != "stale" {
		t.Fatal("old request rejected new credential", status, err)
	}
}
