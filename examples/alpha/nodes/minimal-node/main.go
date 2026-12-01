// Command node lists native Notion MCP tools and makes one native OpenAI request.
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"log"
	"os"
	"os/signal"
	"syscall"
	"time"

	"alloy/node"
	"alloy/provider/openai"

	"github.com/joho/godotenv"
	mcp "github.com/modelcontextprotocol/go-sdk/mcp"
	native "github.com/openai/openai-go/v3"
	"github.com/openai/openai-go/v3/responses"
)

func main() {
	if err := run(); err != nil {
		log.Fatal(err)
	}
}

func run() error {
	if err := godotenv.Load(); err != nil && !os.IsNotExist(err) {
		return err
	}

	serverURL := flag.String("server", os.Getenv("ALLOY_SERVER_URL"), "URL printed by the Alloy server")

	flag.Parse()

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	n, err := node.New(node.Config{
		Name:        "minimal-node",
		ServerURL:   *serverURL,
		ClientToken: os.Getenv("ALLOY_CLIENT_TOKEN"),
	})
	if err != nil {
		return err
	}

	if err := listNotionTools(ctx, n); err != nil {
		return err
	}

	return callModel(ctx, n)
}

func listNotionTools(ctx context.Context, n *node.Node) error {
	ctx, cancel := context.WithTimeout(ctx, time.Minute)
	defer cancel()

	connection, err := n.MCP(ctx, "notion")
	if err != nil {
		return err
	}

	client := mcp.NewClient(&mcp.Implementation{Name: "alloy-alpha", Version: "1"}, nil)

	session, err := client.Connect(ctx, &mcp.StreamableClientTransport{
		Endpoint: connection.URL(), HTTPClient: connection.HTTPClient(),
		DisableStandaloneSSE: true, MaxRetries: -1,
	}, &mcp.ClientSessionOptions{ProtocolVersion: "2026-07-28"})
	if err != nil {
		return err
	}
	defer session.Close()

	fmt.Println("Notion MCP tools (through Alloy):")

	for tool, err := range session.Tools(ctx, nil) {
		if err != nil {
			return err
		}

		fmt.Println("-", tool.Name)
	}

	return nil
}

func callModel(ctx context.Context, n *node.Node) error {
	connection, err := n.Provider(ctx, "openai")
	if err != nil {
		return err
	}

	client := openai.Client(connection) // The native OpenAI SDK.

	stream := client.Responses.NewStreaming(ctx, responses.ResponseNewParams{
		Model: "gpt-6-luna",
		Input: responses.ResponseNewParamsInputUnion{OfInputItemList: responses.ResponseInputParam{
			responses.ResponseInputItemParamOfMessage("Say hello in one sentence.", responses.EasyInputMessageRoleUser),
		}},
		Store: native.Bool(false),
	})
	defer stream.Close()

	completed := false

	for stream.Next() {
		event := stream.Current()
		switch event.Type {
		case "response.output_text.delta":
			fmt.Print(event.Delta)
		case "response.completed":
			completed = true
		case "response.failed", "response.incomplete", "error":
			return errors.New("OpenAI response did not complete successfully")
		}
	}

	if err := stream.Err(); err != nil {
		return err
	}

	if !completed {
		return errors.New("OpenAI stream ended before response.completed")
	}

	fmt.Println()

	return nil
}
