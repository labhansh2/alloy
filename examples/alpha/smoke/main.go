// Command smoke runs the alpha event server against a fixture upstream.
package main

import (
	"context"
	"fmt"
	"log"
	"net/http"
	"net/http/httptest"
	"os"
	"os/signal"
	"syscall"

	"alloy/examples/alpha/internal/eventsetup"
	"alloy/mcp"
	"alloy/provider"
	"alloy/server"
	"alloy/service"

	native "github.com/modelcontextprotocol/go-sdk/mcp"
)

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	if err := run(ctx); err != nil {
		log.Fatal(err)
	}
}

func run(ctx context.Context) error {
	srv := server.New()

	if err := os.Setenv("ALLOY_SMOKE_UPSTREAM_KEY", "smoke-upstream"); err != nil {
		return err
	}

	auth := service.APIKey{Header: "Authorization", Source: service.Environment("ALLOY_SMOKE_UPSTREAM_KEY")}

	if err := srv.AddProvider("openai", provider.Config{HTTP: service.HTTP{BaseURL: os.Getenv("SMOKE_UPSTREAM") + "/v1", Auth: auth}}); err != nil {
		return err
	}

	notion := native.NewServer(&native.Implementation{Name: "notion-smoke", Version: "1"}, nil)
	native.AddTool(notion, &native.Tool{Name: "get_general_notes", Description: "Read the General Notes page"}, func(context.Context, *native.CallToolRequest, struct{}) (*native.CallToolResult, any, error) {
		return &native.CallToolResult{Content: []native.Content{&native.TextContent{Text: "General Notes contains a study journal."}}}, nil, nil
	})

	clients, err := os.Create("/tmp/notion-tool-clients.txt")
	if err != nil {
		return err
	}

	defer clients.Close()

	notion.AddReceivingMiddleware(func(next native.MethodHandler) native.MethodHandler {
		return func(ctx context.Context, method string, req native.Request) (native.Result, error) {
			result, err := next(ctx, method, req)
			if err == nil && method == "tools/list" {
				params := req.GetSession().(*native.ServerSession).InitializeParams()
				if params != nil && params.ClientInfo != nil {
					_, err = fmt.Fprintln(clients, params.ClientInfo.Name)
				}
			}

			return result, err
		}
	})

	handler := native.NewStreamableHTTPHandler(func(*http.Request) *native.Server { return notion }, nil)

	upstream := httptest.NewServer(handler)
	defer upstream.Close()

	if err := srv.AddMCP("notion", mcp.Config{URL: upstream.URL, Auth: auth}); err != nil {
		return err
	}

	if err := srv.SetEventStorePath("/tmp/events.sqlite"); err != nil {
		return err
	}

	if err := eventsetup.AddMessageClients(srv, os.Getenv("SMOKE_PUBLISHER_TOKEN"), os.Getenv("SMOKE_SUBSCRIBER_TOKEN")); err != nil {
		return err
	}

	file, err := eventsetup.AddRelay(srv, os.Getenv("SMOKE_CODEX_TOKEN"), os.Getenv("SMOKE_OPENCODE_TOKEN"), "/tmp/relay.jsonl")
	if err != nil {
		return err
	}

	defer file.Close()

	return srv.Run(ctx)
}
