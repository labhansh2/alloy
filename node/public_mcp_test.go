package node_test

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"

	"alloy/mcp"
	"alloy/node"
	"alloy/server"
)

func TestPublicMCPRequiresReadyTunnel(t *testing.T) {
	srv := server.New()
	if err := srv.AddMCP("notes", mcp.Config{URL: "https://example.com/mcp", Auth: func(*http.Request) error { return nil }}); err != nil {
		t.Fatal(err)
	}

	if err := srv.AddClient("app", server.Client{Token: clientToken, MCP: []string{"notes"}}); err != nil {
		t.Fatal(err)
	}

	start(t, srv.Run, srv.Ready())

	n, err := node.New(node.Config{Name: "app", ServerURL: "http://" + srv.Addr(), ClientToken: clientToken})
	if err != nil {
		t.Fatal(err)
	}

	if _, err := n.PublicMCP(context.Background(), "notes"); err == nil {
		t.Fatal("public discovery succeeded without a tunnel")
	}

	if _, err := n.MCP(context.Background(), "notes"); err != nil {
		t.Fatal(err)
	}
}

func TestPublicMCPRejectsMissingOrUnsafeEndpoint(t *testing.T) {
	for _, endpoint := range []string{"", "http://127.0.0.1:80/mcp", "https://user:secret@example.com/mcp", "https://example.com/mcp?secret", "https://example.com/mcp#fragment"} {
		t.Run(endpoint, func(t *testing.T) {
			remote := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Query().Get("public") != "true" || r.Header.Get("Authorization") != "Bearer "+clientToken {
					t.Error("discovery must be explicit and authenticated")
				}

				w.Header().Set("Alloy-MCP-Endpoint", endpoint)
				w.WriteHeader(http.StatusNoContent)
			}))
			defer remote.Close()

			n, err := node.New(node.Config{Name: "app", ServerURL: remote.URL, ClientToken: clientToken})
			if err != nil {
				t.Fatal(err)
			}

			if _, err := n.PublicMCP(context.Background(), "notes"); err == nil {
				t.Fatal("invalid public endpoint accepted")
			}
		})
	}
}
