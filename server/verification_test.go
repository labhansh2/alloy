package server_test

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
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
		if r.URL.Path == "/models" && r.Header.Get("Authorization") != "Bearer good-key" {
			w.WriteHeader(http.StatusUnauthorized)
		}
	}))
	defer upstream.Close()

	srv := server.New(server.WithCredentialStore("shared", &authMemoryStore{}))
	if err := srv.AddAuth("shared", service.APIKey{}); err != nil {
		t.Fatal(err)
	}

	config := service.HTTP{BaseURL: upstream.URL, Auth: service.Use("shared", service.Bearer()), Verify: &service.Verification{Path: "check"}}
	if err := srv.AddHTTP("api", config); err != nil {
		t.Fatal(err)
	}

	config.Verify = &service.Verification{Path: "models"}
	if err := srv.AddProvider("api", custom.Provider(config)); err != nil {
		t.Fatal(err)
	}

	login := func(key string) error {
		return srv.LoginAuth(t.Context(), service.LoginOptions{Replace: true, ReadSecret: func(context.Context) (string, error) { return key, nil }}, "http/api")
	}
	if err := login("good-key"); err != nil {
		t.Fatal(err)
	}

	before, err := srv.AuthStatus(t.Context(), "http/api")
	if err != nil || before.Verification.State != "verified" || before.Verification.Path != "check" {
		t.Fatal(before, err)
	}

	if err := login("bad-key"); !errors.Is(err, service.ErrVerificationFailed) {
		t.Fatal(err)
	}

	after, err := srv.AuthStatus(t.Context(), "http/api")
	if err != nil || *after.Verification != *before.Verification {
		t.Fatal("failed candidate changed active evidence", before, after, err)
	}

	if result, err := srv.VerifyAuth(t.Context(), "provider/api"); err != nil || result.State != "verified" || result.Path != "models" {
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

type querySigningDriver struct{ calls atomic.Int32 }

func signature(r *http.Request, body []byte) string {
	return fmt.Sprintf("%x", sha256.Sum256([]byte(strings.Join([]string{
		r.Method, r.URL.EscapedPath(), r.URL.Query().Get("keep"), r.Header.Get("X-Feature"), string(body),
	}, "\n"))))
}

func (*querySigningDriver) Inspect(context.Context) (service.Status, error) {
	return service.Status{State: "ready"}, nil
}

func (*querySigningDriver) Login(context.Context, service.LoginOptions) error { return nil }

func (d *querySigningDriver) Authenticate(r *http.Request) error {
	d.calls.Add(1)

	query := r.URL.Query()
	if r.Body == nil || r.GetBody == nil || r.Header.Get("X-Feature") != "on" || r.Header.Get("Authorization") != "" ||
		r.Header.Get("X-Strip") != "" || query.Has("signature") || len(r.Trailer) != 0 || r.Header.Get("Trailer") != "" ||
		strings.Contains(r.RequestURI, "caller-signature") {
		return errors.New("unprepared request")
	}

	body, err := io.ReadAll(r.Body)
	if err != nil {
		return err
	}

	r.Body.Close()

	again, err := r.GetBody()
	if err != nil {
		return err
	}
	defer again.Close()

	copyBody, err := io.ReadAll(again)
	if err != nil || string(copyBody) != string(body) || int64(len(body)) != r.ContentLength {
		return errors.New("inconsistent upload")
	}

	query.Set("signature", signature(r, body))
	// The driver cannot replace the transport upload.
	r.Body = io.NopCloser(strings.NewReader("synthetic-secret"))
	r.GetBody = nil
	r.URL.RawQuery = query.Encode()

	return nil
}

func TestVerificationAndForwardingAllowQuerySigning(t *testing.T) {
	for _, kind := range []string{"http", "provider"} {
		t.Run(kind, func(t *testing.T) {
			var calls atomic.Int32

			upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				calls.Add(1)

				body, err := io.ReadAll(r.Body)
				if err != nil || len(r.Trailer) != 0 || r.URL.Path != "/v1/check" || r.URL.Query().Get("signature") != signature(r, body) || r.Header.Get("X-Feature") != "on" || r.Header.Get("Authorization") != "" {
					t.Error("query signing or request policy diverged between verification and forwarding")
				}

				_, _ = w.Write(body)
			}))
			defer upstream.Close()

			driver := &querySigningDriver{}
			srv := server.New(server.WithAuthDriver("query", func(service.DriverConfig) (service.Driver, error) { return driver, nil }))
			config := service.HTTP{
				BaseURL: upstream.URL + "/v1", Auth: service.Custom{Driver: "query"},
				MaxRequestBytes: 4,
				Request:         service.RequestPolicy{SetHeaders: map[string]string{"X-Feature": "on"}, StripHeaders: []string{"X-Strip"}, StripQuery: []string{"signature"}},
				Verify:          &service.Verification{Path: "check"},
			}

			var err error
			if kind == "http" {
				err = srv.AddHTTP("api", config)
			} else {
				err = srv.AddProvider("api", custom.Provider(config))
			}

			if err != nil {
				t.Fatal(err)
			}

			resource := kind + "/api"
			if err := srv.LoginAuth(t.Context(), service.LoginOptions{}, resource); err != nil {
				t.Fatal("setup rejected query signing", err)
			}

			if result, err := srv.VerifyAuth(t.Context(), resource); err != nil || result.State != "verified" {
				t.Fatal(result, err)
			}

			token := strings.Repeat("s", 32)

			grant := server.Client{Token: token}
			if kind == "http" {
				grant.HTTP = []string{"api"}
			} else {
				grant.Providers = []string{"api"}
			}

			if err := srv.AddClient("consumer", grant); err != nil {
				t.Fatal(err)
			}

			n := httpNode(t, runHTTPServer(t, srv), token)

			var (
				baseURL string
				client  *http.Client
			)

			if kind == "http" {
				connection, err := n.HTTP(t.Context(), "api")
				if err != nil {
					t.Fatal(err)
				}

				baseURL, client = connection.BaseURL(), connection.HTTPClient()
			} else {
				connection, err := n.Provider(t.Context(), "api")
				if err != nil {
					t.Fatal(err)
				}

				baseURL, client = connection.BaseURL(), connection.HTTPClient()
			}

			status, err := srv.AuthStatus(t.Context(), resource)
			if err != nil || status.Verification.State != "stale" {
				t.Fatal("opaque evidence considered current", status, err)
			}

			for _, upload := range []string{"", "\x00\xff", "abcd", "abcde"} {
				r, _ := http.NewRequestWithContext(t.Context(), "POST", baseURL+"check?signature=caller-signature&keep=yes", strings.NewReader(upload))
				r.Header.Set("Authorization", "Bearer "+token)
				r.Header.Set("X-Strip", "caller")
				r.Header.Set("X-Feature", "caller")

				if upload != "" {
					r.ContentLength = -1
					r.Trailer = http.Header{"X-Secret": {"caller-secret"}}
				}

				response, err := client.Do(r)
				if err != nil {
					t.Fatal(err)
				}

				data, err := io.ReadAll(response.Body)
				response.Body.Close()

				if len(upload) > 4 {
					if response.StatusCode != 413 {
						t.Fatal("oversized upload accepted")
					}
				} else if err != nil || response.StatusCode != 200 || string(data) != upload {
					t.Fatal("signed forwarding failed", response.Status, err)
				}
			}

			if calls.Load() != 5 || driver.calls.Load() != 5 {
				t.Fatal("unexpected authentication or upstream calls", driver.calls.Load(), calls.Load())
			}
		})
	}
}

type bearerDriver struct {
	companyDriver
	value string
}

func (d *bearerDriver) Authenticate(r *http.Request) error {
	r.Header.Set("Authorization", d.value)
	return nil
}

func (d *bearerDriver) CurrentBearerCredential(context.Context) (string, error) {
	if d.value == "" {
		return "", errors.New("synthetic-secret")
	}

	return d.value, nil
}

func (d *bearerDriver) Logout(context.Context) error {
	return errors.New("synthetic-secret")
}

func TestOptionalDriverEvidenceAndLogout(t *testing.T) {
	var calls atomic.Int32

	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)

		if r.Header.Get("Authorization") != "Bearer active" {
			t.Error("wrong credential")
		}
	}))
	defer upstream.Close()

	d := &bearerDriver{value: "Bearer active"}
	store := &authMemoryStore{data: []byte("retained")}

	srv := server.New(server.WithCredentialStore("http/api", store), server.WithAuthDriver("custom", func(service.DriverConfig) (service.Driver, error) { return d, nil }))
	if err := srv.AddHTTP("api", service.HTTP{BaseURL: upstream.URL, Auth: service.Custom{Driver: "custom"}, Verify: &service.Verification{Path: "check"}}); err != nil {
		t.Fatal(err)
	}

	if _, err := srv.VerifyAuth(t.Context(), "http/api"); err != nil {
		t.Fatal(err)
	}

	for value, want := range map[string]string{"Bearer active": "verified", "Bearer rotated": "stale", "": "stale"} {
		d.value = value

		status, err := srv.AuthStatus(t.Context(), "http/api")
		if err != nil || status.Verification.State != want || calls.Load() != 1 {
			t.Fatal("unexpected evidence or upstream traffic", status, err)
		}
	}

	if _, err := srv.LogoutAuth(t.Context(), "http/api"); err == nil || strings.Contains(err.Error(), "synthetic") || string(store.data) != "retained" {
		t.Fatal("logout failure leaked or fell back to deletion")
	}
}
