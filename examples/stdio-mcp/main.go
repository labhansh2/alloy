// Command stdio-mcp runs an Alloy server and a node with a self-contained
// stdio upstream. Only the child writes MCP protocol messages to stdout.
package main

import (
	"context"
	"crypto/rand"
	"fmt"
	"log"
	"os"
	"time"

	"alloy/mcp"
	"alloy/node"
	"alloy/server"
	native "github.com/modelcontextprotocol/go-sdk/mcp"
)

func main() {
	if err := run(); err != nil {
		log.Fatal(err)
	}
}

func run() error {
	if len(os.Args) == 2 && os.Args[1] == "--stdio" {
		upstream := native.NewServer(&native.Implementation{Name: "greetings", Version: "1"}, nil)
		native.AddTool(upstream, &native.Tool{Name: "hello"}, func(context.Context, *native.CallToolRequest, struct{}) (*native.CallToolResult, any, error) {
			return &native.CallToolResult{Content: []native.Content{&native.TextContent{Text: "hello from stdio"}}}, nil, nil
		})

		return upstream.Run(context.Background(), &native.StdioTransport{})
	}

	exe, err := os.Executable()
	if err != nil {
		return err
	}

	srv := server.New()
	if err := srv.AddMCP("greetings", mcp.Config{Command: exe, Args: []string{"--stdio"}}); err != nil {
		return err
	}

	token := rand.Text() + rand.Text()
	if err := srv.AddClient("demo", server.Client{Token: token, MCP: []string{"greetings"}}); err != nil {
		return err
	}

	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()

	done := make(chan error, 1)

	go func() { done <- srv.Run(ctx) }()

	select {
	case err := <-done:
		return err
	case <-srv.Ready():
	}

	err = call(ctx, "http://"+srv.Addr(), token)

	cancel()

	if stopErr := <-done; stopErr != nil {
		return stopErr
	}

	return err
}

func call(ctx context.Context, url, token string) error {
	n, err := node.New(node.Config{Name: "demo", ServerURL: url, ClientToken: token})
	if err != nil {
		return err
	}

	conn, err := n.MCP(ctx, "greetings")
	if err != nil {
		return err
	}

	session, err := mcp.Connect(ctx, conn)
	if err != nil {
		return err
	}
	defer session.Close()

	result, err := session.CallTool(ctx, &native.CallToolParams{Name: "hello", Arguments: struct{}{}})
	if err != nil {
		return err
	}

	if result.IsError || len(result.Content) != 1 {
		return fmt.Errorf("unexpected hello result")
	}

	fmt.Println(result.Content[0].(*native.TextContent).Text)

	return nil
}
