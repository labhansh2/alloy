package server

import (
	"context"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"alloy/harness"
	"alloy/mcp"
	"alloy/node"
	"alloy/provider"
	"alloy/tunnel"
)

func TestLocalAccessIsExplicitAndFull(t *testing.T) {
	srv := New()
	token := strings.Repeat("l", 48)
	r := httptest.NewRequest(http.MethodGet, "/", nil)
	r.Header.Set("Authorization", "Bearer "+token)

	if _, ok := srv.authenticate(r); ok {
		t.Fatal("local authority enabled implicitly")
	}

	if err := srv.EnableLocalAccess(token); err != nil {
		t.Fatal(err)
	}

	if err := srv.AddProvider("test", provider.Config{BaseURL: "https://example.com", Auth: func(*http.Request) error { return nil }}); err != nil {
		t.Fatal(err)
	}

	if err := srv.AddMCP("test", mcp.Config{URL: "https://example.com/mcp", Auth: func(*http.Request) error { return nil }}); err != nil {
		t.Fatal(err)
	}

	if err := srv.AddHarnessProfile("native", harness.Profile{Provider: "test", MCP: []string{"test"}, Codex: &harness.CodexOptions{}}); err != nil {
		t.Fatal(err)
	}

	if err := srv.SetEventStorePath(filepath.Join(t.TempDir(), "events.sqlite")); err != nil {
		t.Fatal(err)
	}

	scopedToken := strings.Repeat("s", 48)
	if err := srv.AddClient("scoped", Client{Token: scopedToken}); err != nil {
		t.Fatal(err)
	}

	runEventServer(t, srv)

	if err := srv.EnableLocalAccess(token); err == nil {
		t.Fatal("changed local token after startup")
	}

	n, err := node.New(node.Config{Name: "same-user-node", ServerURL: "http://" + srv.Addr(), ClientToken: token})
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

	if _, err := scoped.Provider(t.Context(), "test"); err == nil {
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
	if err := srv.EnableLocalAccess(token); err != nil {
		t.Fatal(err)
	}

	for _, name := range []string{"first", "second"} {
		r := httptest.NewRequest(http.MethodPost, "/", nil)
		r.Header.Set("Authorization", "Bearer "+token)
		r.Header.Set("X-Alloy-Node", name)

		identity, ok := srv.authenticate(r)
		if !ok || identity != name {
			t.Fatal("local node event owner lost")
		}
	}
}

func TestLocalAuthorityCannotBeTunneled(t *testing.T) {
	open := func(context.Context, string) (tunnel.Session, error) {
		t.Fatal("opener called during configuration")
		return nil, nil
	}

	first := New()
	if err := first.EnableLocalAccess(strings.Repeat("a", 48)); err != nil {
		t.Fatal(err)
	}

	if err := first.EnableTunnel(open); err == nil {
		t.Fatal("local authority exposed through tunnel")
	}

	second := New()
	if err := second.EnableTunnel(open); err != nil {
		t.Fatal(err)
	}

	if err := second.EnableLocalAccess(strings.Repeat("a", 48)); err == nil {
		t.Fatal("local authority allowed with preconfigured tunnel")
	}
}
