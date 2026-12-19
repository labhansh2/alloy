package server_test

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"alloy/credentials"
	"alloy/provider/custom"
	"alloy/server"
	"alloy/service"
)

func keyInput(value string) func(context.Context) (string, error) {
	return func(context.Context) (string, error) { return value, nil }
}

func keySetupServer(t *testing.T, endpoint string, store credentials.Store, verify *service.Verification) *server.Server {
	t.Helper()

	srv := server.New(server.WithCredentialStore("http/api", store))

	err := srv.AddHTTP("api", service.HTTP{
		BaseURL: endpoint, Auth: service.APIKey{Header: "Authorization"}, Verify: verify,
	})
	if err != nil {
		t.Fatal(err)
	}

	return srv
}

func keyEvidence(t *testing.T, srv *server.Server, resource, want string) service.VerificationResult {
	t.Helper()

	status, err := srv.AuthStatus(t.Context(), resource)
	if err != nil || status.Verification == nil || status.Verification.State != want {
		t.Fatalf("%s: want %s verification, got %+v (%v)", resource, want, status.Verification, err)
	}

	return *status.Verification
}

func TestKeySetupPublishesOnlyItsInitialProbes(t *testing.T) {
	var httpCalls, providerCalls atomic.Int32

	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer new-key" {
			t.Error("probe used wrong credential")
		}

		var calls *atomic.Int32

		switch r.URL.Path {
		case "/check":
			calls = &httpCalls
		case "/models":
			calls = &providerCalls
		default:
			t.Errorf("unexpected probe: %s", r.URL.Path)
			w.WriteHeader(http.StatusNotFound)

			return
		}

		if calls.Add(1) == 1 {
			w.WriteHeader(http.StatusOK)

			return
		}

		w.WriteHeader(http.StatusServiceUnavailable)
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

	if err := srv.LoginAuth(t.Context(), service.LoginOptions{ReadSecret: keyInput("new-key")}, "provider/api"); err != nil {
		t.Fatal(err)
	}

	for resource, path := range map[string]string{"http/api": "check", "provider/api": "models"} {
		probe := keyEvidence(t, srv, resource, "verified")
		if probe.Path != path || probe.StatusCode != http.StatusOK || probe.Method != http.MethodGet || probe.CheckedAt.IsZero() {
			t.Fatalf("%s: wrong probe metadata: %+v", resource, probe)
		}
	}

	if httpCalls.Load() != 1 || providerCalls.Load() != 1 {
		t.Fatalf("setup probes: http=%d provider=%d", httpCalls.Load(), providerCalls.Load())
	}

	result, err := srv.VerifyAuth(t.Context(), "http/api")
	if !errors.Is(err, service.ErrVerificationFailed) || result.StatusCode != http.StatusServiceUnavailable || httpCalls.Load() != 2 || providerCalls.Load() != 1 {
		t.Fatalf("explicit verification did not make one fresh probe: %+v (%v)", result, err)
	}

	keyEvidence(t, srv, "http/api", "unavailable")
	keyEvidence(t, srv, "provider/api", "verified")
}

func TestKeySetupReusesExistingAndEnvironmentKeys(t *testing.T) {
	for _, source := range []string{"managed", "environment"} {
		t.Run(source, func(t *testing.T) {
			var calls atomic.Int32

			upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				calls.Add(1)

				if r.Header.Get("X-Api-Key") != "existing-key" {
					t.Error("probe did not use existing vendor header")
				}
			}))
			defer upstream.Close()

			store := &authMemoryStore{}
			srv := server.New(server.WithCredentialStore("http/api", store))
			config := service.HTTP{
				BaseURL: upstream.URL, Verify: &service.Verification{Path: "check"},
				Auth: service.APIKey{Header: "X-Api-Key"},
			}

			if source == "environment" {
				t.Setenv("ALLOY_TEST_SETUP_KEY", "existing-key")

				config.Auth = service.APIKey{Header: "X-Api-Key", Source: service.Environment("ALLOY_TEST_SETUP_KEY")}
			}

			if err := srv.AddHTTP("api", config); err != nil {
				t.Fatal(err)
			}

			if source == "managed" {
				if err := srv.LoginAuth(t.Context(), service.LoginOptions{ReadSecret: keyInput("existing-key")}); err != nil {
					t.Fatal(err)
				}
			}

			before, saved := calls.Load(), string(store.data)

			err := srv.LoginAuth(t.Context(), service.LoginOptions{ReadSecret: func(context.Context) (string, error) {
				t.Fatal("existing authority prompted for input")

				return "", nil
			}})
			if err != nil || calls.Load() != before+1 || string(store.data) != saved {
				t.Fatalf("reuse: probes=%d, record changed=%t, error=%v", calls.Load()-before, string(store.data) != saved, err)
			}

			keyEvidence(t, srv, "http/api", "verified")
		})
	}
}

type setupSaveStore struct {
	authMemoryStore
	save func(credentials.Record, []byte) error
}

func (s *setupSaveStore) WithRecord(ctx context.Context, work func(credentials.Record) error) error {
	return s.authMemoryStore.WithRecord(ctx, func(record credentials.Record) error {
		return work(setupSaveRecord{Record: record, save: s.save})
	})
}

type setupSaveRecord struct {
	credentials.Record
	save func(credentials.Record, []byte) error
}

func (r setupSaveRecord) Save(data []byte) error {
	if r.save != nil {
		return r.save(r.Record, data)
	}

	return r.Record.Save(data)
}

func TestKeySetupSaveAndCancellationOutcomes(t *testing.T) {
	for _, phase := range []string{"save error", "cancel during probe", "cancel after save", "no verify"} {
		t.Run(phase, func(t *testing.T) {
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()

			var calls atomic.Int32

			upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				calls.Add(1)

				if phase == "cancel during probe" && r.Header.Get("Authorization") == "Bearer candidate" {
					cancel()
				}

				w.WriteHeader(http.StatusOK)
			}))
			defer upstream.Close()

			store := &setupSaveStore{}

			verify := &service.Verification{Path: "check"}
			if phase == "no verify" {
				verify = nil
			}

			srv := keySetupServer(t, upstream.URL, store, verify)
			if err := srv.LoginAuth(t.Context(), service.LoginOptions{ReadSecret: keyInput("previous")}); err != nil {
				t.Fatal(err)
			}

			previous := string(store.data)

			if phase == "save error" {
				store.save = func(credentials.Record, []byte) error { return errors.New("fixture save error") }
			}

			if phase == "cancel after save" {
				store.save = func(record credentials.Record, data []byte) error {
					err := record.Save(data)

					cancel()

					return err
				}
			}

			if phase == "no verify" {
				if err := srv.LoginAuth(ctx, service.LoginOptions{Replace: true, ReadSecret: keyInput("candidate")}); err != nil {
					t.Fatal(err)
				}

				if calls.Load() != 0 || string(store.data) == previous {
					t.Fatal("unconfigured setup probed upstream or failed to save")
				}

				keyEvidence(t, srv, "http/api", "unconfigured")

				return
			}

			before := keyEvidence(t, srv, "http/api", "verified")
			err := srv.LoginAuth(ctx, service.LoginOptions{Replace: true, ReadSecret: keyInput("candidate")})
			after := keyEvidence(t, srv, "http/api", "verified")

			switch phase {
			case "save error":
				if !errors.Is(err, service.ErrUnavailable) || string(store.data) != previous || after != before {
					t.Fatalf("failed save changed the active record or evidence: %v", err)
				}
			case "cancel during probe":
				if !errors.Is(err, context.Canceled) || string(store.data) != previous || after != before {
					t.Fatalf("canceled setup changed the active record or evidence: %v", err)
				}
			case "cancel after save":
				if err != nil || string(store.data) == previous || after == before {
					t.Fatalf("completed save lost its outcome or evidence: %v", err)
				}
			}

			if calls.Load() != 2 {
				t.Fatalf("wanted one probe per setup, got %d total", calls.Load())
			}
		})
	}
}

func waitForKeyProbe(t *testing.T, entered <-chan struct{}) {
	t.Helper()

	select {
	case <-entered:
	case <-time.After(5 * time.Second):
		t.Fatal("probe did not reach upstream")
	}
}

func TestKeySetupDiscardsEvidenceAfterConcurrentRecordChange(t *testing.T) {
	for _, change := range []string{"replacement", "logout"} {
		t.Run(change, func(t *testing.T) {
			entered, release := make(chan struct{}), make(chan struct{})

			upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.Header.Get("Authorization") == "Bearer candidate" {
					close(entered)
					<-release
				}

				w.WriteHeader(http.StatusOK)
			}))
			defer upstream.Close()

			store := &authMemoryStore{}
			verify := &service.Verification{Path: "check"}
			first := keySetupServer(t, upstream.URL, store, verify)
			second := keySetupServer(t, upstream.URL, store, verify)

			ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
			defer cancel()

			// Simulate another process mutating the same locked record.
			if err := first.LoginAuth(ctx, service.LoginOptions{ReadSecret: keyInput("previous")}); err != nil {
				t.Fatal(err)
			}

			before := keyEvidence(t, first, "http/api", "verified")
			done := make(chan error, 1)

			go func() {
				done <- first.LoginAuth(ctx, service.LoginOptions{Replace: true, ReadSecret: keyInput("candidate")})
			}()

			unblock := sync.OnceFunc(func() { close(release) })
			defer unblock()

			waitForKeyProbe(t, entered)

			if change == "replacement" {
				if err := second.LoginAuth(ctx, service.LoginOptions{Replace: true, ReadSecret: keyInput("winner")}); err != nil {
					t.Fatal(err)
				}
			} else if _, err := second.LogoutAuth(ctx, "http/api"); err != nil {
				t.Fatal(err)
			}

			winner := string(store.data)

			unblock()

			if err := <-done; !errors.Is(err, service.ErrUnavailable) || string(store.data) != winner {
				t.Fatalf("conflict allowed candidate to overwrite the record: %v", err)
			}

			// The first server keeps only its original evidence, which is now stale.
			after := keyEvidence(t, first, "http/api", "stale")
			after.State = before.State

			if after != before {
				t.Fatal("losing candidate published evidence")
			}
		})
	}
}

func TestManagedKeyLateProbeCannotOverwriteReplacementEvidence(t *testing.T) {
	var block atomic.Bool

	entered, release := make(chan struct{}), make(chan struct{})

	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if block.Load() && r.Header.Get("Authorization") == "Bearer previous" {
			close(entered)
			<-release

			w.WriteHeader(http.StatusUnauthorized)

			return
		}

		w.WriteHeader(http.StatusOK)
	}))
	defer upstream.Close()

	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()

	srv := keySetupServer(t, upstream.URL, &authMemoryStore{}, &service.Verification{Path: "check"})
	if err := srv.LoginAuth(ctx, service.LoginOptions{ReadSecret: keyInput("previous")}); err != nil {
		t.Fatal(err)
	}

	block.Store(true)

	done := make(chan error, 1)

	go func() {
		result, err := srv.VerifyAuth(ctx, "http/api")
		if result.State != "rejected" {
			t.Errorf("explicit caller lost its own result: %+v", result)
		}

		done <- err
	}()

	unblock := sync.OnceFunc(func() { close(release) })
	defer unblock()

	waitForKeyProbe(t, entered)

	if err := srv.LoginAuth(ctx, service.LoginOptions{Replace: true, ReadSecret: keyInput("replacement")}); err != nil {
		t.Fatal(err)
	}

	before := keyEvidence(t, srv, "http/api", "verified")

	unblock()

	if err := <-done; !errors.Is(err, service.ErrVerificationFailed) {
		t.Fatal(err)
	}

	if after := keyEvidence(t, srv, "http/api", "verified"); after != before {
		t.Fatal("old result overwrote evidence for the replacement")
	}
}
