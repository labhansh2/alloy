package server

import (
	"context"
	"errors"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"alloy/harness"
	"alloy/internal/localstate"
	"alloy/internal/wire"
	"alloy/mcp"
	"alloy/node"
	"alloy/provider"
	"alloy/service"
	"alloy/tunnel"
)

func TestLocalAccessIsExplicitAndFull(t *testing.T) {
	root := localTestHome(t)
	srv := New(WithName("work"), WithAccess(SameUser()))
	token := strings.Repeat("l", 48)
	r := httptest.NewRequest(http.MethodGet, "/", nil)
	r.Header.Set("Authorization", "Bearer "+token)

	if _, ok := srv.authenticate(r); ok {
		t.Fatal("local authority enabled implicitly")
	}

	if err := srv.AddProvider("test", provider.Config{HTTP: service.HTTP{BaseURL: "https://example.com", Auth: service.NoAuth{}}}); err != nil {
		t.Fatal(err)
	}

	if err := srv.AddMCP("test", mcp.Config{URL: "https://example.com/mcp", Auth: service.NoAuth{}}); err != nil {
		t.Fatal(err)
	}

	if err := srv.AddHarnessProfile("native", harness.Profile{Provider: "test", MCP: []string{"test"}, Codex: &harness.CodexOptions{}}); err != nil {
		t.Fatal(err)
	}

	if err := srv.SetEventStorePath(filepath.Join(t.TempDir(), "events.sqlite")); err != nil {
		t.Fatal(err)
	}

	scopedToken := strings.Repeat("s", 48)
	if err := srv.AddClient("scoped", Client{Token: scopedToken, Providers: []string{"test"}}); err != nil {
		t.Fatal(err)
	}

	runEventServer(t, srv)

	binding := publishedBinding(t, root, srv, "work")
	if binding.Token == token {
		t.Fatal("server used a caller-provided credential")
	}

	n, err := node.New(node.Config{Name: "same-user-node", ServerName: "work"})
	if err != nil {
		t.Fatal(err)
	}

	if _, err := n.Provider(t.Context(), "test"); err != nil {
		t.Fatal(err)
	}

	if _, err := n.MCP(t.Context(), "test"); err != nil {
		t.Fatal(err)
	}

	if _, err := n.HarnessProfile(t.Context(), "native"); err != nil {
		t.Fatal(err)
	}

	if _, err := n.Subscribe(t.Context(), "inbox", "any.subject.v1"); err != nil {
		t.Fatal(err)
	}

	if _, err := n.Publish(t.Context(), "any.subject.v1", "message"); err != nil {
		t.Fatal(err)
	}

	scoped, err := node.New(node.Config{Name: "scoped", ServerURL: "http://" + srv.Addr(), ClientToken: scopedToken})
	if err != nil {
		t.Fatal(err)
	}

	if _, err := scoped.Provider(t.Context(), "test"); err != nil {
		t.Fatal(err)
	}

	if _, err := scoped.MCP(t.Context(), "test"); err == nil {
		t.Fatal("scoped token inherited local authority")
	}

	if _, err := scoped.Publish(t.Context(), "any.subject.v1", "denied"); err == nil {
		t.Fatal("scoped token inherited local event authority")
	}

	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan error, 1)

	go func() { done <- n.Run(ctx) }()

	select {
	case <-n.Ready():
	case err := <-done:
		t.Fatal(err)
	case <-time.After(5 * time.Second):
		t.Fatal("node handshake timed out")
	}
	// Server-side observation follows handshake acknowledgement asynchronously.
	deadline := time.Now().Add(time.Second)
	for len(srv.ConnectedNodes()) == 0 && time.Now().Before(deadline) {
		time.Sleep(time.Millisecond)
	}

	nodes := srv.ConnectedNodes()
	if len(nodes) != 1 || nodes[0].Name != "same-user-node" {
		t.Errorf("nodes = %+v", nodes)
	}

	cancel()

	if err := <-done; err != nil {
		t.Fatal(err)
	}

	deadline = time.Now().Add(time.Second)
	for len(srv.ConnectedNodes()) != 0 && time.Now().Before(deadline) {
		time.Sleep(time.Millisecond)
	}

	if len(srv.ConnectedNodes()) != 0 {
		t.Fatal("disconnected node still live")
	}

	wrong, _ := node.New(node.Config{Name: "other-user", ServerURL: "http://" + srv.Addr(), ClientToken: strings.Repeat("x", 48)})
	if _, err := wrong.Provider(t.Context(), "test"); err == nil {
		t.Fatal("wrong local token admitted")
	}
}

func TestLocalEventOwnersDoNotCollapse(t *testing.T) {
	srv := New()

	token := strings.Repeat("l", 48)
	if err := srv.installLocalDigest(token); err != nil {
		t.Fatal(err)
	}

	for _, name := range []string{"first", "second"} {
		r := httptest.NewRequest(http.MethodPost, "/", nil)
		r.Header.Set("Authorization", "Bearer "+token)
		r.Header.Set("X-Alloy-Node", name)

		identity, ok := srv.authenticate(r)
		if !ok || identity.name != name {
			t.Fatal("local node event owner lost")
		}
	}
}

func TestLocalAuthorityCannotBeTunneled(t *testing.T) {
	open := func(context.Context, string) (tunnel.Session, error) {
		t.Fatal("opener called during configuration")
		return nil, nil
	}

	first := New(WithName("work"), WithAccess(SameUser()))

	if err := first.EnableTunnel(open); err == nil {
		t.Fatal("local authority exposed through tunnel")
	}

	second := New(WithName("work"))
	if err := second.EnableTunnel(open); err != nil {
		t.Fatal(err)
	}

	WithAccess(SameUser())(second)
	requireStartupFailure(t, second, "same-user access cannot be combined with a public tunnel")
}

func TestNamedServerDoesNotPublishByDefault(t *testing.T) {
	root := localTestHome(t)
	srv := New(WithName("work"))
	runEventServer(t, srv)

	if srv.LocalGeneration() != "" {
		t.Fatal("scoped-only server reports a publication")
	}

	if _, err := localstate.Read(root, "work"); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("named server published without same-user access:", err)
	}

	req, err := http.NewRequestWithContext(t.Context(), http.MethodPost, "http://"+srv.Addr()+wire.PublishPath, strings.NewReader(`{"subject":"jobs","payload":1}`))
	if err != nil {
		t.Fatal(err)
	}

	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("unauthenticated publish: %s", resp.Status)
	}
}

func TestSameUserValidatesBeforeStarting(t *testing.T) {
	root := localTestHome(t)
	for _, tc := range []struct {
		name    string
		options []Option
		want    string
	}{
		{"unnamed", []Option{WithAccess(SameUser())}, "server name must be"},
		{"storage-only name", []Option{WithName("work.local"), WithAccess(SameUser())}, "server name must be"},
		{"zero policy", []Option{WithName("work"), WithAccess(Access{})}, "invalid or repeated access policy"},
		{"repeated", []Option{WithName("work"), WithAccess(SameUser()), WithAccess(SameUser())}, "invalid or repeated access policy"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			requireStartupFailure(t, New(tc.options...), tc.want)
		})
	}

	if _, err := os.Stat(root); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("invalid options touched the Alloy root:", err)
	}
}

func TestSameUserStartupFailuresReleaseName(t *testing.T) {
	for _, stage := range []string{"before reservation", "during listen", "after listen", "listen error", "storage error", "publication error"} {
		t.Run(stage, func(t *testing.T) {
			root := localTestHome(t)
			srv := New(WithName("work"), WithAccess(SameUser()))

			if stage == "storage error" {
				if err := srv.SetEventStorePath(t.TempDir()); err != nil {
					t.Fatal(err)
				}
			}

			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()

			if stage == "before reservation" {
				cancel()
			}

			listenErr := errors.New("listener unavailable")

			var listener net.Listener

			err := srv.run(ctx, func(ctx context.Context, network, address string) (net.Listener, error) {
				if stage == "during listen" {
					cancel()
					return nil, ctx.Err()
				}

				if stage == "listen error" {
					return nil, listenErr
				}

				var err error

				listener, err = (&net.ListenConfig{}).Listen(ctx, network, address)
				if err != nil {
					return nil, err
				}

				if stage == "after listen" {
					cancel()
				}

				if stage == "publication error" {
					dir := filepath.Join(root, ".discovery")
					if err := os.Chmod(dir, 0755); err != nil {
						listener.Close()
						t.Fatal(err)
					}

					t.Cleanup(func() { _ = os.Chmod(dir, 0700) })
				}

				return listener, nil
			})

			switch stage {
			case "listen error":
				if !errors.Is(err, listenErr) {
					t.Fatalf("expected listener error, got %v", err)
				}
			case "storage error":
				if err == nil || !strings.Contains(err.Error(), "open event store") {
					t.Fatalf("expected event store error, got %v", err)
				}
			case "publication error":
				if err == nil || !strings.Contains(err.Error(), "publish local server") {
					t.Fatalf("expected publication error, got %v", err)
				}

				if err := os.Chmod(filepath.Join(root, ".discovery"), 0700); err != nil {
					t.Fatal(err)
				}
			default:
				if err != nil {
					t.Fatal(err)
				}
			}

			select {
			case <-srv.Ready():
				t.Fatal("incomplete startup signaled readiness")
			default:
			}

			if srv.Addr() != "" || srv.LocalGeneration() != "" || srv.localDigest != nil {
				t.Fatal("incomplete startup retained a listener address, generation, or credential")
			}

			if _, err := localstate.Read(root, "work"); !errors.Is(err, os.ErrNotExist) {
				t.Fatal("incomplete startup left a binding:", err)
			}

			if listener != nil {
				if err := listener.Close(); !errors.Is(err, net.ErrClosed) {
					t.Fatal("listener left open:", err)
				}
			}

			reservation, err := localstate.Reserve(root, "work")
			if err != nil {
				t.Fatal("alias not released:", err)
			}

			if err := reservation.Close(); err != nil {
				t.Fatal(err)
			}
		})
	}
}

func TestSameUserWithdrawsBeforeClosingListener(t *testing.T) {
	root := localTestHome(t)
	srv := New(WithName("work"), WithAccess(SameUser()))

	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()

	check := func() {
		if _, err := localstate.Read(root, "work"); !errors.Is(err, os.ErrNotExist) {
			t.Error("binding still present as the listener closed:", err)
		}

		if next, err := localstate.Reserve(root, "work"); err == nil {
			next.Close()
			t.Error("alias released before the listener was closed")
		}
	}

	done := make(chan error, 1)

	go func() {
		done <- srv.run(ctx, func(ctx context.Context, network, address string) (net.Listener, error) {
			listener, err := (&net.ListenConfig{}).Listen(ctx, network, address)
			if err != nil {
				return nil, err
			}

			return &onCloseListener{Listener: listener, check: check}, nil
		})
	}()

	select {
	case <-srv.Ready():
	case err := <-done:
		t.Fatal("failed to start:", err)
	case <-time.After(5 * time.Second):
		t.Fatal("server did not become ready")
	}

	old := publishedBinding(t, root, srv, "work")
	requireStartupFailure(t, New(WithName("work"), WithAccess(SameUser())), "already reserved")

	cancel()

	select {
	case err := <-done:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(7 * time.Second):
		t.Fatal("server did not stop")
	}

	next := New(WithName("work"), WithAccess(SameUser()))
	runEventServer(t, next)

	current := publishedBinding(t, root, next, "work")
	if old.Generation == current.Generation || old.Token == current.Token {
		t.Fatal("replacement reused a generation or token")
	}

	n, err := node.New(node.Config{Name: "worker", ServerName: "work"})
	if err != nil {
		t.Fatal(err)
	}

	if _, err := n.Publish(t.Context(), "jobs", nil); err != nil {
		t.Fatal(err)
	}

	stale, err := node.New(node.Config{Name: "worker", ServerURL: current.URL, ClientToken: old.Token})
	if err != nil {
		t.Fatal(err)
	}

	if _, err := stale.Publish(t.Context(), "jobs", nil); err == nil || !strings.Contains(err.Error(), "401") {
		t.Fatalf("old token accepted by replacement: %v", err)
	}
}

type onCloseListener struct {
	net.Listener
	once  sync.Once
	check func()
}

func (l *onCloseListener) Close() error {
	l.once.Do(l.check)
	return l.Listener.Close()
}

func localTestHome(t *testing.T) string {
	t.Helper()

	storageHome(t)

	root, err := localstate.Root()
	if err != nil {
		t.Fatal(err)
	}

	return root
}

func publishedBinding(t *testing.T, root string, srv *Server, name string) localstate.Binding {
	t.Helper()

	binding, err := localstate.Read(root, name)
	if err != nil {
		t.Fatal(err)
	}

	if binding.URL != "http://"+srv.Addr() || binding.Generation != srv.LocalGeneration() {
		t.Fatal("binding does not describe the ready server")
	}

	return binding
}
