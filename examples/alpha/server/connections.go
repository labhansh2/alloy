package main

import (
	"alloy/mcp"
	"alloy/provider/openai"
	"alloy/server"
	"alloy/service"
)

func addConnections(srv *server.Server, apiKey string) error {
	auth := service.APIKey{}
	if apiKey != "" {
		auth.Source = service.Environment("OPENAI_API_KEY")
	}

	if err := srv.AddProvider("openai", openai.Provider(openai.WithAuth(auth))); err != nil {
		return err
	}

	// Keep the separate OpenAI API alias for existing relay grants.
	if apiKey != "" {
		if err := srv.AddProvider("openai-api", openai.Provider(openai.WithAuth(auth))); err != nil {
			return err
		}
	}

	notion := mcp.Config{
		URL: "https://mcp.notion.com/mcp",
		Auth: mcp.Authorization{
			Scopes:           []string{"default"},
			IntrospectionURL: "https://mcp.notion.com/introspect",
			IdentityFields:   []string{"user_id", "workspace_id"},
		},
	}

	if err := srv.AddMCP("notion", notion); err != nil {
		return err
	}

	return nil
}
