// Command server runs the minimal Alloy SDK example.
package main

import (
	"context"
	"flag"
	"log"
	"os"
	"os/signal"
	"syscall"

	"alloy/credentials"
	"alloy/mcp"
	"alloy/provider/openai"
	"alloy/server"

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

	flag.Parse()

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	srv := server.New()
	if err := srv.AddProvider("openai", openai.Provider()); err != nil {
		return err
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

	if err := srv.AddClient("minimal-node", server.Client{
		Token:     os.Getenv("ALLOY_CLIENT_TOKEN"),
		Providers: []string{"openai"},
		MCP:       []string{"notion"},
	}); err != nil {
		return err
	}

	if mcpCallToken := os.Getenv("ALLOY_MCP_CALL_TOKEN"); mcpCallToken != "" {
		if err := srv.AddClient("mcp-call", server.Client{
			Token:     mcpCallToken,
			Providers: []string{"openai"},
			MCP:       []string{"notion"},
		}); err != nil {
			return err
		}
	}

	return srv.Run(ctx)
}
