package main

import (
	"alloy/credentials"
	"alloy/mcp"
	"alloy/provider"
	"alloy/provider/openai"
	"alloy/server"
)

func addConnections(srv *server.Server, apiKey string) error {
	if err := srv.AddProvider("openai", openai.Provider()); err != nil {
		return err
	}

	// Keep API-key inference separate from the saved ChatGPT-plan registration.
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

	return nil
}
