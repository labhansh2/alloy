package main

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"alloy/mcp"
	"alloy/node"
	"alloy/provider"
	"alloy/server"

	native "github.com/modelcontextprotocol/go-sdk/mcp"
)

func TestWorkflowPaginationHistoryAndCallLimit(t *testing.T) {
	for _, test := range []struct {
		name           string
		exceed, unsafe bool
	}{{name: "complete"}, {name: "limit", exceed: true}, {name: "reject-overwrite", unsafe: true}} {
		t.Run(test.name, func(t *testing.T) {
			var calls, requests atomic.Int32

			upstream := native.NewServer(&native.Implementation{Name: "test", Version: "1"}, &native.ServerOptions{PageSize: 1})
			for _, name := range []string{"notion-search", "notion-fetch"} {
				native.AddTool(upstream, &native.Tool{Name: name}, func(context.Context, *native.CallToolRequest, struct{}) (*native.CallToolResult, any, error) {
					calls.Add(1)
					return &native.CallToolResult{Content: []native.Content{&native.TextContent{Text: "test result"}}}, nil, nil
				})
			}

			upstream.AddTool(updateTool(t), func(_ context.Context, request *native.CallToolRequest) (*native.CallToolResult, error) {
				var args map[string]any
				if err := json.Unmarshal(request.Params.Arguments, &args); err != nil {
					t.Error(err)
				}

				if len(args) != 5 || args["command"] != "insert_content" || args["page_id"] != "page" || args["content"] != "run log" || args["position"].(map[string]any)["type"] != "end" || args["allow_async"] != false {
					t.Error("unsafe or incorrect page update forwarded")
				}

				calls.Add(1)

				return &native.CallToolResult{Content: []native.Content{&native.TextContent{Text: "inserted"}}}, nil
			})

			remote := httptest.NewServer(native.NewStreamableHTTPHandler(func(*http.Request) *native.Server { return upstream }, &native.StreamableHTTPOptions{JSONResponse: true}))
			defer remote.Close()

			model := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				index := int(requests.Add(1))

				var body struct {
					Input []struct {
						Type             string `json:"type"`
						EncryptedContent string `json:"encrypted_content"`
					} `json:"input"`
					Tools   []json.RawMessage `json:"tools"`
					Include []string          `json:"include"`
					Stream  bool              `json:"stream"`
				}
				if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
					t.Error(err)
				}

				if len(body.Tools) != 3 {
					t.Error("paginated tools were lost")
				}

				if len(body.Include) != 1 || body.Include[0] != "reasoning.encrypted_content" {
					t.Error("stateless reasoning content was not requested")
				}

				reasoning, outputs := 0, 0

				for _, item := range body.Input {
					if item.Type == "reasoning" {
						reasoning++

						if item.EncryptedContent != "opaque" {
							t.Error("encrypted reasoning content was lost")
						}
					}

					if item.Type == "function_call_output" {
						outputs++
					}
				}

				if reasoning != index-1 || outputs != index-1 {
					t.Errorf("lost native history: reasoning=%d outputs=%d request=%d", reasoning, outputs, index)
				}

				if !body.Stream {
					t.Error("ChatGPT response must be streamed")
				}

				w.Header().Set("Content-Type", "text/event-stream")

				if test.unsafe {
					writeCompleted(w, `{"id":"unsafe","object":"response","status":"completed","output":[{"type":"function_call","name":"notion_append_log","call_id":"bad","arguments":"{\"page_id\":\"page\",\"content\":\"log\",\"command\":\"replace_content\"}"}]}`)
					return
				}

				if index <= maxToolRounds || test.exceed {
					writeCompleted(w, fmt.Sprintf(`{"id":"resp_%d","object":"response","status":"completed","output":[{"id":"reason_%d","type":"reasoning","summary":[],"encrypted_content":"opaque"},{"type":"function_call","name":"notion_append_log","call_id":"call_%d","arguments":"{\"page_id\":\"page\",\"content\":\"run log\"}"}]}`, index, index, index))
					return
				}

				writeCompleted(w, `{"id":"final","object":"response","status":"completed","output":[{"type":"message","role":"assistant","content":[{"type":"output_text","text":"finished"}]}]}`)
			}))
			defer model.Close()

			srv := server.New()
			if err := srv.AddMCP("notion", mcp.Config{URL: remote.URL, Auth: func(*http.Request) error { return nil }}); err != nil {
				t.Fatal(err)
			}

			if err := srv.AddProvider("openai", provider.Config{BaseURL: model.URL, Auth: func(*http.Request) error { return nil }}); err != nil {
				t.Fatal(err)
			}

			const token = "workflow-test-client-token-0123456789abcdef"
			if err := srv.AddClient("test", server.Client{Token: token, Providers: []string{"openai"}, MCP: []string{"notion"}}); err != nil {
				t.Fatal(err)
			}

			ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
			defer cancel()

			done := make(chan error, 1)

			go func() { done <- srv.Run(ctx) }()

			t.Cleanup(func() {
				cancel()

				if err := <-done; err != nil {
					t.Error(err)
				}
			})

			select {
			case <-srv.Ready():
			case <-ctx.Done():
				t.Fatal("server did not become ready")
			}

			n, err := node.New(node.Config{Name: "test", ServerURL: "http://" + srv.Addr(), ClientToken: token})
			if err != nil {
				t.Fatal(err)
			}

			err = runChat(ctx, n)
			if test.unsafe {
				if err == nil || !strings.Contains(err.Error(), "invalid arguments") {
					t.Fatalf("expected unsafe insertion rejection, got %v", err)
				}

				if calls.Load() != 0 || requests.Load() != 1 {
					t.Fatal("unsafe insertion reached upstream")
				}

				return
			}

			if test.exceed {
				if err == nil || !strings.Contains(err.Error(), "tool-call limit") {
					t.Fatalf("expected call limit, got %v", err)
				}
			} else if err != nil {
				t.Fatal(err)
			}

			if calls.Load() != maxToolRounds || requests.Load() != maxToolRounds+1 {
				t.Fatalf("unexpected calls=%d requests=%d", calls.Load(), requests.Load())
			}
		})
	}
}

func writeCompleted(w http.ResponseWriter, response string) {
	_, _ = fmt.Fprintf(w, "event: response.completed\ndata: {\"type\":\"response.completed\",\"response\":%s}\n\n", response)
}
