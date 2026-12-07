// Daily brief: combines GitHub HTTP with shared AgentMail and Notion MCP connections.
package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"os"
	"time"

	"alloy/mcp"
	"alloy/node"
	"github.com/joho/godotenv"
	nativeMCP "github.com/modelcontextprotocol/go-sdk/mcp"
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

	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()

	config := node.Config{Name: "daily-brief", ServerURL: os.Getenv("ALLOY_SERVER_URL"), ClientToken: os.Getenv("ALLOY_BRIEF_TOKEN")}
	if name := os.Getenv("ALLOY_SERVER_NAME"); name != "" {
		config.ServerName, config.ServerURL, config.ClientToken = name, "", ""
	}

	n, err := node.New(config)
	if err != nil {
		return err
	}

	github, err := n.HTTP(ctx, "github")
	if err != nil {
		return err
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, github.BaseURL()+"user", nil)
	if err != nil {
		return err
	}

	req.Header.Set("User-Agent", "alloy-daily-brief")

	response, err := github.HTTPClient().Do(req)
	if err != nil {
		return errors.New("GitHub request failed")
	}
	defer response.Body.Close()

	if response.StatusCode != http.StatusOK {
		return fmt.Errorf("GitHub: HTTP %d", response.StatusCode)
	}

	account, err := io.ReadAll(io.LimitReader(response.Body, 64<<10))
	if err != nil {
		return err
	}

	observations := "GitHub account: " + string(account) + "\n"

	for _, source := range []struct {
		name, tool string
		arguments  map[string]any
	}{
		{"agentmail", "list_inboxes", map[string]any{"limit": 5}},
		{"notion", "notion-get-self", map[string]any{}},
	} {
		connection, err := n.MCP(ctx, source.name)
		if err != nil {
			return err
		}

		session, err := mcp.Connect(ctx, connection)
		if err != nil {
			return fmt.Errorf("%s MCP connection failed", source.name)
		}

		result, err := session.CallTool(ctx, &nativeMCP.CallToolParams{Name: source.tool, Arguments: source.arguments})
		_ = session.Close()

		if err != nil || result.IsError {
			return fmt.Errorf("%s lookup failed", source.name)
		}

		observations += source.name + ":\n"

		for _, item := range result.Content {
			if text, ok := item.(*nativeMCP.TextContent); ok {
				observations += text.Text + "\n"
			}
		}
	}

	fmt.Print(observations)

	return nil
}
