// Command server runs the minimal Alloy SDK example.
package main

import (
	"context"
	"errors"
	"flag"
	"log"
	"os"
	"os/signal"
	"syscall"

	"alloy/credentials"
	"alloy/examples/alpha/internal/eventdemo"
	"alloy/mcp"
	"alloy/provider"
	"alloy/provider/openai"
	"alloy/server"
	"alloy/tunnel/ngrok"

	"github.com/joho/godotenv"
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

	login := flag.Bool("login", false, "set up Notion and OpenAI authentication, then exit")
	tunnel := flag.Bool("tunnel", false, "publish authenticated MCP routes through ngrok while the server runs")

	flag.Parse()

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	srv := server.New()

	if err := srv.AddProvider("openai", openai.Provider()); err != nil {
		return err
	}

	// Keep API-key inference separate from the saved ChatGPT-plan registration.
	apiKey := os.Getenv("OPENAI_API_KEY")
	if apiKey != "" {
		auth, err := provider.BearerToken(apiKey)
		if err != nil {
			return err
		}

		if err := srv.AddProvider("openai-api", provider.Config{BaseURL: "https://api.openai.com/v1", Auth: auth}); err != nil {
			return err
		}
	}

	store, err := credentials.NewStore(credentials.Namespace{Server: "alpha", Integration: "mcp.oauth.notion", Account: "default"})
	if err != nil {
		return err
	}

	notion, err := mcp.OAuth(mcp.OAuthConfig{
		URL: "https://mcp.notion.com/mcp", Store: store,
		Scopes: []string{"default"}, TokenEnv: "NOTION_MCP_TOKEN",
		IntrospectionURL: "https://mcp.notion.com/introspect",
		IdentityFields:   []string{"user_id", "workspace_id"},
	})
	if err != nil {
		return err
	}

	if err := srv.AddMCP("notion", notion); err != nil {
		return err
	}

	if *login {
		return srv.Login(ctx, server.LoginOptions{Method: "browser"})
	}

	if *tunnel {
		if err := srv.EnableTunnel(ngrok.Open); err != nil {
			return err
		}
	}

	if err := srv.AddClient("minimal-node", server.Client{
		Token:     os.Getenv("ALLOY_CLIENT_TOKEN"),
		Providers: []string{"openai"},
		MCP:       []string{"notion"},
	}); err != nil {
		return err
	}

	if mcpCallToken := os.Getenv("ALLOY_MCP_CALL_TOKEN"); mcpCallToken != "" {
		if err := srv.AddClient("mcp-call-codex-node", server.Client{
			Token:     mcpCallToken,
			Providers: []string{"openai"},
			MCP:       []string{"notion"},
		}); err != nil {
			return err
		}
	}

	if apiToken := os.Getenv("ALLOY_MCP_API_TOKEN"); apiToken != "" {
		if apiKey == "" {
			return errors.New("ALLOY_MCP_API_TOKEN requires server-side OPENAI_API_KEY")
		}

		if err := srv.AddClient("mcp-call-api-node", server.Client{
			Token: apiToken, Providers: []string{"openai-api"}, MCP: []string{"notion"},
		}); err != nil {
			return err
		}
	}

	if err := addEventClients(srv); err != nil {
		return err
	}

	return srv.Run(ctx)
}

func addEventClients(srv *server.Server) error {
	if path := os.Getenv("ALLOY_EVENT_STORE_PATH"); path != "" {
		if err := srv.SetEventStorePath(path); err != nil {
			return err
		}
	}

	if token := os.Getenv("ALLOY_EVENT_PUBLISHER_TOKEN"); token != "" {
		if err := srv.AddClient("event-publisher-node", server.Client{
			Token: token, Events: server.EventGrants{Publish: []string{eventdemo.Subject}},
		}); err != nil {
			return err
		}
	}

	if token := os.Getenv("ALLOY_EVENT_SUBSCRIBER_TOKEN"); token != "" {
		return srv.AddClient("event-subscriber-node", server.Client{
			Token: token, Events: server.EventGrants{Subscribe: []string{eventdemo.Subject}},
		})
	}

	return nil
}
