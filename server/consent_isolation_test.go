package server

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net/http"
	"net/http/httptest"
	"net/url"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"alloy/mcp"
	"alloy/service"
)

func TestMCPConsentDoesNotBlockSharedNamespaceStartup(t *testing.T) {
	storageHome(t)

	var (
		origin               string
		registrations, calls atomic.Int32
	)

	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		w.Header().Set("Content-Type", "application/json")

		switch r.URL.Path {
		case "/.well-known/oauth-protected-resource/mcp":
			fmt.Fprintf(w, `{"resource":%q,"authorization_servers":[%q]}`, origin+"/mcp", origin)
		case "/.well-known/oauth-authorization-server":
			fmt.Fprintf(w, `{"issuer":%q,"authorization_endpoint":%q,"token_endpoint":%q,"registration_endpoint":%q,"response_types_supported":["code"],"code_challenge_methods_supported":["S256"],"token_endpoint_auth_methods_supported":["none"]}`, origin, origin+"/authorize", origin+"/token", origin+"/register")
		case "/register":
			registrations.Add(1)

			var form struct {
				RedirectURIs []string `json:"redirect_uris"`
			}
			if err := json.NewDecoder(r.Body).Decode(&form); err != nil || len(form.RedirectURIs) != 1 {
				t.Errorf("invalid registration: %v", err)
				w.WriteHeader(http.StatusBadRequest)

				return
			}

			fmt.Fprintf(w, `{"client_id":"test-client","token_endpoint_auth_method":"none","redirect_uris":[%q]}`, form.RedirectURIs[0])
		default:
			t.Errorf("unexpected upstream request: %s", r.URL.Path)
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer upstream.Close()

	origin = upstream.URL

	newServer := func() *Server {
		s := New(WithName("shared"))
		if err := s.SetEventStorePath(filepath.Join(t.TempDir(), "events.sqlite")); err != nil {
			t.Fatal(err)
		}

		if err := s.AddMCP("consent", mcp.Config{URL: origin + "/mcp", Auth: mcp.Authorization{}}); err != nil {
			t.Fatal(err)
		}

		if err := addManagedKey(s); err != nil {
			t.Fatal(err)
		}

		return s
	}

	running := newServer()
	runEventServer(t, running)

	same := newServer()
	entered := make(chan string, 1)
	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan error, 1)

	go func() {
		done <- running.LoginAuth(ctx, service.LoginOptions{OpenBrowser: func(ctx context.Context, link string) error {
			entered <- link

			<-ctx.Done()

			return ctx.Err()
		}}, "mcp/consent")
	}()

	joined := false

	defer func() {
		cancel()

		if !joined {
			select {
			case <-done:
			case <-time.After(5 * time.Second):
				t.Error("login did not stop")
			}
		}
	}()

	var firstLink string
	select {
	case firstLink = <-entered:
	case err := <-done:
		joined = true

		t.Fatalf("login returned before consent: %v", err)
	case <-time.After(5 * time.Second):
		t.Fatal("browser consent did not start")
	}

	assertStatus := func(s *Server, resource, want string, wantErr error) {
		t.Helper()

		ctx, cancel := context.WithTimeout(t.Context(), 200*time.Millisecond)
		defer cancel()

		status, err := s.AuthStatus(ctx, resource)
		if status.State != want || !errors.Is(err, wantErr) {
			t.Fatalf("%s: state=%s err=%v, want %s %v", resource, status.State, err, want, wantErr)
		}
	}
	assertStatus(running, "http/key", "setup_required", nil)
	assertStatus(running, "mcp/consent", "unavailable", context.DeadlineExceeded)
	assertStatus(same, "mcp/consent", "unavailable", context.DeadlineExceeded)

	// The second server has independent event storage but shares the OAuth
	// credential lock. It must become ready before the callback is released.
	var warnings strings.Builder

	output := log.Writer()

	log.SetOutput(&warnings)
	t.Cleanup(func() { log.SetOutput(output) })

	runEventServer(t, same)()

	if strings.Contains(warnings.String(), `"mcp/consent"`) {
		t.Errorf("startup warned about an uninspected profile: %s", warnings.String())
	}

	if calls.Load() != 3 {
		t.Fatalf("inspection or startup contacted upstream: %d requests", calls.Load())
	}

	cancel()

	select {
	case err := <-done:
		joined = true

		if !errors.Is(err, context.Canceled) {
			t.Fatalf("login cancellation: %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("login did not cancel")
	}

	assertStatus(running, "mcp/consent", "setup_required", nil)

	ctx, cancelRetry := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancelRetry()

	err := newServer().LoginAuth(ctx, service.LoginOptions{OpenBrowser: func(_ context.Context, link string) error {
		first, firstErr := url.Parse(firstLink)

		second, secondErr := url.Parse(link)
		if firstErr != nil || secondErr != nil || second.Query().Get("client_id") != "test-client" ||
			first.Query().Get("redirect_uri") == "" || first.Query().Get("redirect_uri") != second.Query().Get("redirect_uri") {
			t.Error("retry did not use the saved registration")
		}

		cancelRetry()

		return nil
	}}, "mcp/consent")
	if !errors.Is(err, context.Canceled) || registrations.Load() != 1 {
		t.Fatalf("retry did not retain registration: %v, registrations=%d", err, registrations.Load())
	}
}

func TestStartupAuthWarningsShareDeadline(t *testing.T) {
	var deadlines []time.Time

	inspect := func(ctx context.Context) (service.Status, error) {
		deadline, ok := ctx.Deadline()
		if !ok {
			t.Error("inspection has no deadline")
		}

		deadlines = append(deadlines, deadline)

		return service.Status{State: "setup_required"}, nil
	}

	srv := New(WithAuthDriver("test", func(service.DriverConfig) (service.Driver, error) {
		return warningInspector{inspect: inspect}, nil
	}))
	for _, name := range []string{"first", "second"} {
		if err := srv.AddHTTP(name, service.HTTP{
			BaseURL: "https://example.com",
			Auth:    service.Custom{Driver: "test"},
		}); err != nil {
			t.Fatal(err)
		}
	}

	var warnings strings.Builder

	output := log.Writer()

	log.SetOutput(&warnings)
	defer log.SetOutput(output)

	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()

	srv.warnAuth(ctx)

	parentDeadline, _ := ctx.Deadline()
	if len(deadlines) != 2 || !deadlines[0].Equal(deadlines[1]) || !deadlines[0].Before(parentDeadline) {
		t.Fatalf("expected both inspections to share a shorter deadline than %s, got %v", parentDeadline, deadlines)
	}

	for _, resource := range []string{"http/first", "http/second"} {
		if !strings.Contains(warnings.String(), fmt.Sprintf("Alloy auth %q is unavailable", resource)) {
			t.Errorf("missing startup warning for %s: %s", resource, warnings.String())
		}
	}
}

type warningInspector struct {
	callbackDriver
	inspect func(context.Context) (service.Status, error)
}

func (d warningInspector) Inspect(ctx context.Context) (service.Status, error) {
	return d.inspect(ctx)
}
