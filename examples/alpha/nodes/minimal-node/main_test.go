package main

import (
	"context"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"

	"alloy/node"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

func TestListNotionToolsUsesNativeMCPWithoutExecutingTools(t *testing.T) {
	const token = "alpha-test-client-token-0123456789abcdef"

	var calls atomic.Int32

	upstream := mcp.NewServer(&mcp.Implementation{Name: "notion-mock", Version: "1"}, nil)
	mcp.AddTool(upstream, &mcp.Tool{Name: "notion-search"}, func(context.Context, *mcp.CallToolRequest, struct{}) (*mcp.CallToolResult, any, error) {
		calls.Add(1)
		return &mcp.CallToolResult{}, nil, nil
	})

	handler := mcp.NewStreamableHTTPHandler(func(*http.Request) *mcp.Server { return upstream }, &mcp.StreamableHTTPOptions{Stateless: true})

	local := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer "+token {
			t.Error("missing Alloy authentication")
		}

		if r.URL.Path == "/v1/mcp/notion" {
			w.WriteHeader(http.StatusNoContent)
			return
		}

		if r.Header.Get("Mcp-Protocol-Version") != "2026-07-28" || r.Header.Get("Mcp-Method") == "" {
			t.Error("missing native protocol headers")
		}

		handler.ServeHTTP(w, r)
	}))
	defer local.Close()

	n, err := node.New(node.Config{Name: "alpha", ServerURL: local.URL, ClientToken: token})
	if err != nil {
		t.Fatal(err)
	}

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	if err := listNotionTools(ctx, n); err != nil {
		t.Fatal(err)
	}

	if calls.Load() != 0 {
		t.Fatal("listing unexpectedly executed a Notion tool")
	}
}
