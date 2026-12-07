// A Go-embedded Alloy server declaring real services. No upstream clients run here.
package main

import (
	"context"
	"flag"
	"log"
	"os"
	"os/signal"
	"syscall"

	"alloy/mcp"
	"alloy/provider"
	"alloy/provider/google"
	"alloy/provider/openai"
	"alloy/server"
	"alloy/service"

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

	login := flag.Bool("login", false, "set up selected connections, or all when none are named")

	flag.Parse()

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	srv := server.New(server.WithName("native-connections"))
	if err := register(srv); err != nil {
		return err
	}

	if *login {
		return loginConnections(ctx, srv, flag.Args()...)
	}

	if err := registerClients(srv); err != nil {
		return err
	}

	return srv.Run(ctx)
}

func loginConnections(ctx context.Context, srv *server.Server, selections ...string) error {
	if len(selections) == 0 {
		return srv.Login(ctx, server.LoginOptions{})
	}

	var (
		openAISelected bool
		declarations   []string
	)

	for _, selection := range selections {
		if selection == "provider/openai" {
			openAISelected = true
			continue
		}

		declarations = append(declarations, selection)
	}

	if len(declarations) > 0 {
		if err := srv.LoginAuth(ctx, service.LoginOptions{}, declarations...); err != nil {
			return err
		}
	}

	if openAISelected {
		return openAIProvider().Login(ctx, provider.LoginOptions{})
	}

	return nil
}

// Different programs share selected upstream connections, not each other's grants.
func registerClients(srv *server.Server) error {
	if err := srv.AddClient("openai-smoke-test", server.Client{
		Token: os.Getenv("ALLOY_OPENAI_TOKEN"), Providers: []string{"openai"},
	}); err != nil {
		return err
	}

	if err := srv.AddClient("inbox-review", server.Client{
		Token: os.Getenv("ALLOY_INBOX_TOKEN"),
		MCP:   []string{"agentmail", "notion"}, Providers: []string{"google"},
	}); err != nil {
		return err
	}

	return srv.AddClient("daily-brief", server.Client{
		Token: os.Getenv("ALLOY_BRIEF_TOKEN"),
		HTTP:  []string{"github"}, MCP: []string{"agentmail", "notion"},
	})
}

func register(srv *server.Server) error {
	if err := srv.AddHTTP("github", service.HTTP{
		BaseURL: "https://api.github.com",
		Auth:    service.APIKey{Header: "Authorization", Source: service.Managed(), SetupURL: "https://github.com/settings/tokens"},
	}); err != nil {
		return err
	}

	if err := srv.AddMCP("agentmail", mcp.Config{
		URL:            "https://mcp.agentmail.to/mcp",
		Authentication: service.APIKey{Header: "X-API-Key", Source: service.Managed(), SetupURL: "https://console.agentmail.to"},
	}); err != nil {
		return err
	}

	if err := srv.AddMCP("notion", mcp.Config{
		URL:            "https://mcp.notion.com/mcp",
		Authentication: mcp.Authorization{Issuer: "https://mcp.notion.com"},
	}); err != nil {
		return err
	}

	localURL := os.Getenv("LOCAL_MCP_URL")
	if localURL == "" {
		localURL = "http://127.0.0.1:3001/mcp"
	}

	if err := srv.AddMCP("local", mcp.Config{
		URL: localURL, Authentication: service.NoAuth{},
	}); err != nil {
		return err
	}

	if err := srv.AddProvider("openai", openAIProvider()); err != nil {
		return err
	}

	return srv.AddProvider("google", google.Provider(
		google.WithAuth(service.APIKey{Source: service.Managed()}),
	))
}

func openAIProvider() provider.Config {
	return openai.Provider(openai.WithoutEnvironmentCredentials())
}
