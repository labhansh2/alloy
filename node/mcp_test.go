package node_test

import (
	"alloy/service"
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"alloy/mcp"
	"alloy/node"
	"alloy/server"

	native "github.com/modelcontextprotocol/go-sdk/mcp"
)

func TestNativeMCPConnection(t *testing.T) {
	for _, test := range []struct {
		jsonResponse bool
		protocol     string
	}{{false, ""}, {true, ""}, {false, "2025-11-25"}, {true, "2025-11-25"}, {false, "2026-07-28"}, {true, "2026-07-28"}} {
		t.Run(fmt.Sprintf("json=%v/protocol=%s", test.jsonResponse, test.protocol), func(t *testing.T) {
			upstream := native.NewServer(&native.Implementation{Name: "upstream", Version: "1"}, nil)
			native.AddTool(upstream, &native.Tool{Name: "echo", Description: "Native echo"}, func(ctx context.Context, request *native.CallToolRequest, in struct {
				Text string `json:"text"`
			}) (*native.CallToolResult, any, error) {
				if in.Text == "ask" {
					answer, err := request.Session.Elicit(ctx, &native.ElicitParams{
						Mode: "url", Message: "Approve?", URL: "https://example.com/approve", ElicitationID: "gateway-test",
					})
					if err != nil {
						return nil, nil, err
					}

					in.Text = answer.Action
				}

				return &native.CallToolResult{Content: []native.Content{&native.TextContent{Text: in.Text}}}, nil, nil
			})
			upstream.AddPrompt(&native.Prompt{Name: "hello"}, func(context.Context, *native.GetPromptRequest) (*native.GetPromptResult, error) {
				return &native.GetPromptResult{Messages: []*native.PromptMessage{{Role: "user", Content: &native.TextContent{Text: "native prompt"}}}}, nil
			})
			upstream.AddResource(&native.Resource{URI: "notes://one", Name: "note"}, func(context.Context, *native.ReadResourceRequest) (*native.ReadResourceResult, error) {
				return &native.ReadResourceResult{Contents: []*native.ResourceContents{{URI: "notes://one", Text: "native resource"}}}, nil
			})

			handler := native.NewStreamableHTTPHandler(func(*http.Request) *native.Server { return upstream }, &native.StreamableHTTPOptions{
				JSONResponse:   test.jsonResponse,
				Stateless:      test.protocol == "",
				SessionTimeout: time.Second,
			})

			remote := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path != "/mcp" || r.Header.Get("Authorization") != "Bearer upstream-secret" {
					t.Error("incorrect upstream endpoint or authority")
				}

				handler.ServeHTTP(w, r)
			}))
			defer remote.Close()

			srv := server.New()

			t.Setenv("TEST_MCP_UPSTREAM_KEY", "upstream-secret")

			if err := srv.AddMCP("notes", mcp.Config{URL: remote.URL + "/mcp", Auth: service.APIKey{Header: "Authorization", Source: service.Environment("TEST_MCP_UPSTREAM_KEY")}}); err != nil {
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

			ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
			defer cancel()

			connection, err := n.MCP(ctx, "notes") // No n.Run required.
			if err != nil {
				t.Fatal(err)
			}

			if connection.Token() != clientToken || strings.Contains(fmt.Sprintf("%+v %#v", connection, connection), clientToken) {
				t.Fatal("connection credential boundary failed")
			}

			client := native.NewClient(&native.Implementation{Name: "ordinary-client", Version: "1"}, &native.ClientOptions{
				ElicitationHandler: func(_ context.Context, request *native.ElicitRequest) (*native.ElicitResult, error) {
					if request.Params.URL != "https://example.com/approve" {
						t.Error("server-to-client request changed")
					}

					return &native.ElicitResult{Action: "decline"}, nil
				},
				Capabilities: &native.ClientCapabilities{Elicitation: &native.ElicitationCapabilities{URL: &native.URLElicitationCapabilities{}}},
			})

			session, err := client.Connect(ctx, &native.StreamableClientTransport{Endpoint: connection.URL(), HTTPClient: connection.HTTPClient()}, &native.ClientSessionOptions{ProtocolVersion: test.protocol})
			if err != nil {
				t.Fatal(err)
			}
			defer session.Close()

			tools, err := session.ListTools(ctx, nil)
			if err != nil || len(tools.Tools) != 1 || tools.Tools[0].Name != "echo" {
				t.Fatalf("native tools: %v, %v", tools, err)
			}

			result, err := session.CallTool(ctx, &native.CallToolParams{Name: "echo", Arguments: map[string]any{"text": "unchanged"}})
			if err != nil || result.Content[0].(*native.TextContent).Text != "unchanged" {
				t.Fatalf("native call: %v, %v", result, err)
			}

			if test.protocol == "2025-11-25" {
				result, err := session.CallTool(ctx, &native.CallToolParams{Name: "echo", Arguments: map[string]any{"text": "ask"}})
				if err != nil || result.Content[0].(*native.TextContent).Text != "decline" {
					t.Fatalf("bidirectional elicitation: %v, %v", result, err)
				}
			}

			prompt, err := session.GetPrompt(ctx, &native.GetPromptParams{Name: "hello"})
			if err != nil || prompt.Messages[0].Content.(*native.TextContent).Text != "native prompt" {
				t.Fatalf("native prompt: %v, %v", prompt, err)
			}

			resource, err := session.ReadResource(ctx, &native.ReadResourceParams{URI: "notes://one"})
			if err != nil || resource.Contents[0].Text != "native resource" {
				t.Fatalf("native resource: %v, %v", resource, err)
			}

			// Dynamic catalogs stay upstream; Alloy does not register tool schemas.
			native.AddTool(upstream, &native.Tool{Name: "new-tool"}, func(context.Context, *native.CallToolRequest, struct{}) (*native.CallToolResult, any, error) {
				return &native.CallToolResult{}, nil, nil
			})

			tools, err = session.ListTools(ctx, nil)
			if err != nil || len(tools.Tools) != 2 {
				t.Fatalf("dynamic tools: %v, %v", tools, err)
			}

			if !srv.RevokeClient("app") {
				t.Fatal("revocation failed")
			}

			if _, err := session.ListTools(ctx, nil); err == nil {
				t.Fatal("revoked native client still admitted")
			}
		})
	}
}

func TestMCPAccessDenied(t *testing.T) {
	srv := server.New()
	if err := srv.AddMCP("notes", mcp.Config{URL: "https://example.com/mcp", Auth: service.NoAuth{}}); err != nil {
		t.Fatal(err)
	}

	if err := srv.AddClient("app", server.Client{Token: clientToken}); err != nil {
		t.Fatal(err)
	}

	start(t, srv.Run, srv.Ready())

	for _, token := range []string{"", clientToken, strings.Repeat("z", 32)} {
		n, err := node.New(node.Config{Name: "app", ServerURL: "http://" + srv.Addr(), ClientToken: token})
		if err != nil {
			t.Fatal(err)
		}

		if _, err := n.MCP(context.Background(), "notes"); err == nil {
			t.Fatal("ungranted connection acquired")
		}

		if _, err := n.MCP(context.Background(), "../notes"); err == nil {
			t.Fatal("invalid name accepted")
		}
	}
}
