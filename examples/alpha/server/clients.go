package main

import (
	"errors"
	"os"

	"alloy/harness"
	"alloy/server"
)

func addClients(srv *server.Server, hasAPIKey bool) error {
	if err := srv.AddClient("minimal-node", server.Client{
		Token:     os.Getenv("ALLOY_CLIENT_TOKEN"),
		Providers: []string{"openai"},
		MCP:       []string{"notion"},
	}); err != nil {
		return err
	}

	if err := srv.AddHarnessProfile("codex-notes", harness.Profile{
		Provider: "openai", MCP: []string{"notion"},
		Codex: &harness.CodexOptions{
			Model: "gpt-6-luna", SandboxMode: "read-only",
			ApprovalPolicy: "never", WebSearchMode: "disabled", DisableShell: true,
		},
	}); err != nil {
		return err
	}

	if mcpCallToken := os.Getenv("ALLOY_MCP_CALL_TOKEN"); mcpCallToken != "" {
		if err := srv.AddClient("mcp-call-codex-node", server.Client{
			Token:           mcpCallToken,
			Providers:       []string{"openai"},
			MCP:             []string{"notion"},
			HarnessProfiles: []string{"codex-notes"},
		}); err != nil {
			return err
		}
	}

	if apiToken := os.Getenv("ALLOY_MCP_API_TOKEN"); apiToken != "" {
		if !hasAPIKey {
			return errors.New("ALLOY_MCP_API_TOKEN requires server-side OPENAI_API_KEY")
		}

		hostedToken := os.Getenv("ALLOY_HOSTED_MCP_TOKEN")
		if hostedToken == "" {
			return errors.New("ALLOY_MCP_API_TOKEN requires a separate ALLOY_HOSTED_MCP_TOKEN")
		}

		if err := srv.AddClient("mcp-call-api-node", server.Client{
			Token: apiToken, Providers: []string{"openai-api"},
		}); err != nil {
			return err
		}

		if err := srv.AddClient("hosted-notion", server.Client{
			Token: hostedToken, MCP: []string{"notion"},
		}); err != nil {
			return err
		}
	}

	return nil
}
