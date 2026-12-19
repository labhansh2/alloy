package node_test

import (
	"context"
	"errors"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"alloy/node"
)

// accessTarget describes one typed access method, the request it must send, and
// the response that counts as success.
type accessTarget struct {
	kind    string
	name    string
	path    string
	query   string
	success int
	body    string
	header  [2]string
	call    func(context.Context, *node.Node, string) error
}

func accessTargets() []accessTarget {
	return []accessTarget{
		{
			kind: "HTTP", name: "control", path: "/alloy/http/control", success: http.StatusNoContent,
			call: func(ctx context.Context, n *node.Node, name string) error {
				_, err := n.HTTP(ctx, name)
				return err
			},
		},
		{
			kind: "provider", name: "router", path: "/alloy/providers/router", success: http.StatusNoContent,
			call: func(ctx context.Context, n *node.Node, name string) error {
				_, err := n.Provider(ctx, name)
				return err
			},
		},
		{
			kind: "MCP", name: "notes", path: "/v1/mcp/notes", success: http.StatusNoContent,
			call: func(ctx context.Context, n *node.Node, name string) error {
				_, err := n.MCP(ctx, name)
				return err
			},
		},
		{
			kind: "public MCP", name: "notes", path: "/v1/mcp/notes", query: "public=true", success: http.StatusNoContent,
			header: [2]string{"Alloy-MCP-Endpoint", "https://tunnel.example.com/mcp"},
			call: func(ctx context.Context, n *node.Node, name string) error {
				_, err := n.PublicMCP(ctx, name)
				return err
			},
		},
		{
			kind: "harness profile", name: "research", path: "/v1/harness/profiles/research", success: http.StatusOK,
			body: `{"provider":"router","mcp":["notes"],"codex":{}}`,
			call: func(ctx context.Context, n *node.Node, name string) error {
				_, err := n.HarnessProfile(ctx, name)
				return err
			},
		},
	}
}

func accessNode(t *testing.T, serverURL, token string) *node.Node {
	t.Helper()

	n, err := node.New(node.Config{Name: "access-test", ServerURL: serverURL, ClientToken: token})
	if err != nil {
		t.Fatal(err)
	}

	return n
}

func TestAccessResolutionSuccess(t *testing.T) {
	for _, target := range accessTargets() {
		t.Run(target.kind, func(t *testing.T) {
			var hits atomic.Int32

			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				hits.Add(1)

				if r.Method != http.MethodGet || r.URL.Path != target.path || r.URL.RawQuery != target.query {
					t.Errorf("unexpected access request: %s %s", r.Method, r.URL)
				}

				if r.Header.Get("Authorization") != "Bearer "+clientToken {
					t.Error("access request did not carry the client token")
				}

				if target.header[0] != "" {
					w.Header().Set(target.header[0], target.header[1])
				}

				w.WriteHeader(target.success)
				_, _ = io.WriteString(w, target.body)
			}))
			defer srv.Close()

			if err := target.call(context.Background(), accessNode(t, srv.URL, clientToken), target.name); err != nil {
				t.Fatalf("successful access rejected: %v", err)
			}

			if hits.Load() != 1 {
				t.Fatalf("access checks = %d; want 1", hits.Load())
			}
		})
	}
}

func TestAccessResolutionRequiresToken(t *testing.T) {
	for _, target := range accessTargets() {
		t.Run(target.kind, func(t *testing.T) {
			var hits atomic.Int32

			srv := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {
				hits.Add(1)
			}))
			defer srv.Close()

			err := target.call(context.Background(), accessNode(t, srv.URL, ""), target.name)
			if err == nil || !strings.Contains(err.Error(), "requires an Alloy client token") {
				t.Fatalf("missing token error = %v", err)
			}

			var accessErr *node.AccessError
			if errors.As(err, &accessErr) || hits.Load() != 0 {
				t.Fatal("missing credentials contacted the server or reported a rejection")
			}
		})
	}
}

func TestAccessResolutionRejectsInvalidNames(t *testing.T) {
	for _, target := range accessTargets() {
		for _, invalid := range []struct{ label, name string }{
			{"empty", ""},
			{"dot", "."},
			{"dotdot", ".."},
			{"traversal", "../" + target.name},
			{"space", "bad name"},
			{"long", strings.Repeat("a", 129)},
		} {
			t.Run(target.kind+"/"+invalid.label, func(t *testing.T) {
				var hits atomic.Int32

				srv := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {
					hits.Add(1)
				}))
				defer srv.Close()

				err := target.call(context.Background(), accessNode(t, srv.URL, clientToken), invalid.name)
				if err == nil || !strings.Contains(err.Error(), "invalid") {
					t.Fatalf("invalid name error = %v", err)
				}

				var accessErr *node.AccessError
				if errors.As(err, &accessErr) || hits.Load() != 0 {
					t.Fatal("invalid name contacted the server or reported a rejection")
				}
			})
		}
	}
}

func TestAccessResolutionRejectsUnexpectedSuccessStatus(t *testing.T) {
	for _, target := range accessTargets() {
		t.Run(target.kind, func(t *testing.T) {
			unexpected := http.StatusOK
			if target.success == http.StatusOK {
				unexpected = http.StatusNoContent
			}

			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				w.WriteHeader(unexpected)
			}))
			defer srv.Close()

			err := target.call(context.Background(), accessNode(t, srv.URL, clientToken), target.name)

			var accessErr *node.AccessError
			if !errors.As(err, &accessErr) || accessErr.StatusCode != unexpected {
				t.Fatalf("unexpected success status error = %v", err)
			}
		})
	}
}

func TestAccessResolutionRejection(t *testing.T) {
	const bodyMarker = "rejected-response-body"

	for _, target := range accessTargets() {
		t.Run(target.kind, func(t *testing.T) {
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.WriteHeader(http.StatusForbidden)
				_, _ = io.WriteString(w, `{"error":"`+bodyMarker+`"}`)
			}))
			defer srv.Close()

			err := target.call(context.Background(), accessNode(t, srv.URL, clientToken), target.name)

			var accessErr *node.AccessError
			if !errors.As(err, &accessErr) || accessErr.StatusCode != http.StatusForbidden {
				t.Fatalf("rejection error = %v", err)
			}

			if !strings.Contains(err.Error(), "(HTTP 403)") {
				t.Fatalf("rejection message lost the status: %v", err)
			}

			if strings.Contains(err.Error(), bodyMarker) || strings.Contains(err.Error(), clientToken) {
				t.Fatalf("rejection error exposed a body or credential: %v", err)
			}
		})
	}
}

func TestAccessResolutionDoesNotFollowRedirects(t *testing.T) {
	for _, target := range accessTargets() {
		t.Run(target.kind, func(t *testing.T) {
			var redirected atomic.Int32

			destination := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {
				redirected.Add(1)
			}))
			defer destination.Close()

			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				http.Redirect(w, r, destination.URL, http.StatusFound)
			}))
			defer srv.Close()

			err := target.call(context.Background(), accessNode(t, srv.URL, clientToken), target.name)

			var accessErr *node.AccessError
			if !errors.As(err, &accessErr) || accessErr.StatusCode != http.StatusFound {
				t.Fatalf("redirect error = %v", err)
			}

			if redirected.Load() != 0 {
				t.Fatal("access check followed a redirect")
			}
		})
	}
}

func TestAccessResolutionTransportFailure(t *testing.T) {
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}

	address := "http://" + listener.Addr().String()
	_ = listener.Close()

	for _, target := range accessTargets() {
		t.Run(target.kind, func(t *testing.T) {
			err := target.call(context.Background(), accessNode(t, address, clientToken), target.name)
			if err == nil || !strings.Contains(err.Error(), "access request failed") {
				t.Fatalf("transport failure error = %v", err)
			}

			var accessErr *node.AccessError
			if errors.As(err, &accessErr) || errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
				t.Fatal("transport failure was reported as a rejection or cancellation")
			}
		})
	}
}

func TestAccessResolutionPreservesCancellation(t *testing.T) {
	for _, target := range accessTargets() {
		t.Run(target.kind, func(t *testing.T) {
			started := make(chan struct{})

			srv := httptest.NewServer(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
				close(started)
				<-r.Context().Done()
			}))
			defer srv.Close()

			ctx, cancel := context.WithCancel(context.Background())
			done := make(chan error, 1)

			go func() {
				done <- target.call(ctx, accessNode(t, srv.URL, clientToken), target.name)
			}()

			select {
			case <-started:
			case <-time.After(5 * time.Second):
				t.Fatal("access check did not reach the server")
			}

			cancel()

			select {
			case err := <-done:
				if !errors.Is(err, context.Canceled) {
					t.Fatalf("cancellation error = %v", err)
				}
			case <-time.After(5 * time.Second):
				t.Fatal("access check ignored cancellation")
			}
		})
	}
}

func TestAccessResolutionPreservesDeadline(t *testing.T) {
	for _, target := range accessTargets() {
		t.Run(target.kind, func(t *testing.T) {
			started := make(chan struct{})

			srv := httptest.NewServer(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
				close(started)
				<-r.Context().Done()
			}))
			defer srv.Close()

			ctx, cancel := context.WithTimeout(context.Background(), 100*time.Millisecond)
			defer cancel()

			done := make(chan error, 1)

			go func() {
				done <- target.call(ctx, accessNode(t, srv.URL, clientToken), target.name)
			}()

			select {
			case <-started:
			case <-time.After(5 * time.Second):
				t.Fatal("access check did not reach the server")
			}

			select {
			case err := <-done:
				if !errors.Is(err, context.DeadlineExceeded) {
					t.Fatalf("deadline error = %v", err)
				}
			case <-time.After(5 * time.Second):
				t.Fatal("access check ignored its deadline")
			}
		})
	}
}

func TestHarnessProfileRejectsMalformedBody(t *testing.T) {
	const maxProfileBytes = 64 << 10

	for _, malformed := range []struct{ label, body string }{
		{"empty", ""},
		{"not-json", "not JSON"},
		{"missing-options", `{"provider":"router"}`},
		{"invalid-provider", `{"provider":"bad name","codex":{}}`},
		{"two-option-sets", `{"provider":"router","codex":{},"opencode":{"model":"m","api":"openai-responses"}}`},
		{"oversized", strings.Repeat(" ", maxProfileBytes+1)},
	} {
		t.Run(malformed.label, func(t *testing.T) {
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				w.WriteHeader(http.StatusOK)
				_, _ = io.WriteString(w, malformed.body)
			}))
			defer srv.Close()

			_, err := accessNode(t, srv.URL, clientToken).HarnessProfile(context.Background(), "research")
			if err == nil || !strings.Contains(err.Error(), "invalid harness profile response") {
				t.Fatalf("malformed profile error = %v", err)
			}
		})
	}
}
