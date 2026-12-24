package node_test

import (
	"context"
	"crypto/x509"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"net/http/httputil"
	"net/url"
	"os"
	"os/exec"
	"strings"
	"testing"
	"time"

	"alloy/mcp"
	"alloy/node"
	"alloy/server"
	"alloy/service"
)

func TestRemoteNode(t *testing.T) {
	// Isolate the test CA: fallback roots are process-wide and can only be set once.
	if os.Getenv("ALLOY_TEST_TLS_CHILD") != "1" {
		cmd := exec.CommandContext(t.Context(), os.Args[0], "-test.run=^TestRemoteNode$")

		cmd.Env = append(os.Environ(), "ALLOY_TEST_TLS_CHILD=1", "GODEBUG=x509usefallbackroots=1")
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("%v: %s", err, out)
		}

		return
	}

	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = io.WriteString(w, "event: message\ndata: {}\n\n")
		w.(http.Flusher).Flush()
		<-r.Context().Done()
	}))
	defer upstream.Close()

	srv := server.New()
	bindStdio(t, srv, stdioConfig(t))

	if err := srv.AddMCP("notes", mcp.Config{URL: upstream.URL, Auth: service.NoAuth{}}); err != nil {
		t.Fatal(err)
	}

	if err := srv.AddClient("http-reader", server.Client{Token: strings.Repeat("r", 48), MCP: []string{"notes"}}); err != nil {
		t.Fatal(err)
	}

	start(t, srv.Run, srv.Ready())

	target, err := url.Parse("http://" + srv.Addr())
	if err != nil {
		t.Fatal(err)
	}

	proxy := httptest.NewTLSServer(httputil.NewSingleHostReverseProxy(target))
	defer proxy.Close()

	roots := x509.NewCertPool()
	roots.AddCert(proxy.Certificate())
	x509.SetFallbackRoots(roots)

	n, err := node.New(node.Config{Name: "http-reader", ServerURL: proxy.URL, ClientToken: strings.Repeat("r", 48)})
	if err != nil {
		t.Fatal(err)
	}

	stop := start(t, n.Run, n.Ready())
	defer stop()

	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()

	session, err := mcp.Connect(ctx, childConnection(t, proxy.URL))
	if err != nil {
		t.Fatal(err)
	}
	defer session.Close()

	if tools, err := session.ListTools(ctx, nil); err != nil || len(tools.Tools) != 1 {
		t.Fatalf("remote stdio: %v", err)
	}

	var denied *node.AccessError
	if _, err := n.MCP(ctx, "private"); !errors.As(err, &denied) || denied.StatusCode != http.StatusForbidden {
		t.Fatal("unexpected access")
	}

	c, err := n.MCP(ctx, "notes")
	if err != nil {
		t.Fatal(err)
	}

	if c.URL() != proxy.URL+"/v1/mcp/notes/http" {
		t.Fatal("MCP origin changed")
	}

	req, err := http.NewRequestWithContext(ctx, "POST", c.URL(), strings.NewReader(`{"jsonrpc":"2.0","id":1,"method":"test"}`))
	if err != nil {
		t.Fatal(err)
	}

	req.Header.Set("Accept", "text/event-stream")

	resp, err := c.HTTPClient().Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()

	b := make([]byte, 6)
	if _, err := io.ReadFull(resp.Body, b); err != nil || string(b) != "event:" {
		t.Fatalf("stream: %s %v", resp.Status, err)
	}
}
