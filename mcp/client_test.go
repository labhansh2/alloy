package mcp

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	native "github.com/modelcontextprotocol/go-sdk/mcp"
)

func TestConnectReturnsNativeSession(t *testing.T) {
	for _, stateless := range []bool{false, true} {
		name := "stateful-json"
		if stateless {
			name = "stateless-sse"
		}

		t.Run(name, func(t *testing.T) {
			srv := native.NewServer(&native.Implementation{Name: "upstream", Version: "1"}, nil)
			native.AddTool(srv, &native.Tool{Name: "read_note"}, func(context.Context, *native.CallToolRequest, struct{}) (*native.CallToolResult, any, error) {
				return &native.CallToolResult{Content: []native.Content{&native.TextContent{Text: "native result"}}}, nil, nil
			})

			handler := native.NewStreamableHTTPHandler(func(*http.Request) *native.Server { return srv }, &native.StreamableHTTPOptions{Stateless: stateless, JSONResponse: !stateless})

			upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.Header.Get("Authorization") != "Bearer test-alloy-token" {
					t.Error("connection authority missing")
				}

				handler.ServeHTTP(w, r)
			}))
			defer upstream.Close()

			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()

			session, err := Connect(ctx, NewConnection(upstream.URL, "test-alloy-token"))
			if err != nil {
				t.Fatal(err)
			}
			defer session.Close()

			tools, err := session.ListTools(ctx, nil)
			if err != nil || len(tools.Tools) != 1 || tools.Tools[0].Name != "read_note" {
				t.Fatal("native discovery failed", err)
			}

			result, err := session.CallTool(ctx, &native.CallToolParams{Name: "read_note", Arguments: map[string]any{}})
			if err != nil || result.IsError || len(result.Content) != 1 {
				t.Fatal("native tool call failed", err)
			}

			if result.Content[0].(*native.TextContent).Text != "native result" {
				t.Fatal("native result changed")
			}
		})
	}
}
