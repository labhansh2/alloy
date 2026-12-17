package main

import (
	"context"
	"errors"
	"fmt"
	"log"
	"time"

	"alloy/mcp"
	"alloy/node"

	native "github.com/modelcontextprotocol/go-sdk/mcp"
)

func main() {
	if err := run(); err != nil {
		log.Fatal(err)
	}
}

func run() error {
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()

	n, err := node.New(node.Config{Name: "cli-auth-mcp", ServerName: "cli-auth-smoke"})
	if err != nil {
		return err
	}

	for _, check := range []struct {
		resource string
		tool     string
		args     map[string]any
	}{
		{resource: "notion", tool: "notion-get-self", args: map[string]any{}},
		{resource: "agentmail", tool: "list_inboxes", args: map[string]any{"limit": 5}},
		{resource: "drive", tool: "list_recent_files", args: map[string]any{"pageSize": 1, "excludeContentSnippets": true}},
	} {
		connection, err := n.MCP(ctx, check.resource)
		if err != nil {
			return fmt.Errorf("resolve %s connection: %w", check.resource, err)
		}

		session, err := mcp.Connect(ctx, connection)
		if err != nil {
			return fmt.Errorf("connect to %s MCP", check.resource)
		}

		result, callErr := session.CallTool(ctx, &native.CallToolParams{Name: check.tool, Arguments: check.args})
		_ = session.Close()

		if callErr != nil {
			return fmt.Errorf("%s read failed: %w", check.resource, callErr)
		}

		if result.IsError {
			return fmt.Errorf("%s returned an MCP tool error", check.resource)
		}

		fmt.Printf("%s: read succeeded (%d content blocks)\n", check.resource, len(result.Content))
	}

	browse, err := n.MCP(ctx, "browse")
	if err != nil {
		return fmt.Errorf("resolve browse connection: %w", err)
	}

	session, err := mcp.Connect(ctx, browse)
	if err != nil {
		return errors.New("connect to browse MCP")
	}
	defer session.Close()

	tools, err := session.ListTools(ctx, &native.ListToolsParams{})
	if err != nil {
		return fmt.Errorf("list browse tools: %w", err)
	}

	for _, tool := range tools.Tools {
		fmt.Printf("browse tool: %s\n", tool.Name)
	}

	return nil
}
