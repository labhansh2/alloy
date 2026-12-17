// Package harness describes native harness settings resolved through Alloy.
// Applications still own the harness process, workspace, and sessions.
package harness

import (
	"alloy/internal/nodesession"
	"errors"
	"strings"

	"alloy/mcp"
	"alloy/provider"
)

// Profile composes registered resources with exactly one set of native options.
// Fields contain configuration, never credentials. Provider and MCP names
// refer to existing registrations on the Alloy server.
type Profile struct {
	Provider string           `json:"provider"`
	MCP      []string         `json:"mcp,omitempty"`
	Codex    *CodexOptions    `json:"codex,omitempty"`
	OpenCode *OpenCodeOptions `json:"opencode,omitempty"`
}

// CodexOptions supplies defaults for the native Codex SDK. Empty native
// options leave the SDK defaults in effect.
type CodexOptions struct {
	Model          string `json:"model,omitempty"`
	SandboxMode    string `json:"sandboxMode,omitempty"`
	ApprovalPolicy string `json:"approvalPolicy,omitempty"`
	WebSearchMode  string `json:"webSearchMode,omitempty"`
	DisableShell   bool   `json:"disableShell,omitempty"`
}

// OpenCodeAPI identifies the native OpenCode V2 provider adapter.
type OpenCodeAPI string

const (
	OpenAIResponses       OpenCodeAPI = "openai-responses"
	OpenAIChatCompletions OpenCodeAPI = "openai-chat-completions"
)

// OpenCodeOptions specifies a model and the protocol supported by its
// registered provider. The model is an upstream model ID, not an Alloy name.
type OpenCodeOptions struct {
	Model string      `json:"model"`
	API   OpenCodeAPI `json:"api"`
}

// Connection is an authorized profile and native connection settings. The
// connection values retain the node's existing Alloy token and grants.
type Connection struct {
	Profile  Profile
	Provider provider.Connection       `json:"-"`
	MCP      map[string]mcp.Connection `json:"-"`
}

// Validate checks the profile structure without connecting or running a harness.
func (p Profile) Validate() error {
	if (p.Codex == nil) == (p.OpenCode == nil) {
		return errors.New("exactly one harness profile kind is required")
	}

	if !nodesession.ValidResourceName(p.Provider) {
		return errors.New("invalid harness profile provider name")
	}

	seen := make(map[string]bool, len(p.MCP))
	for _, name := range p.MCP {
		if !nodesession.ValidResourceName(name) || seen[name] {
			return errors.New("invalid or duplicate harness profile MCP name")
		}

		// Codex MCP server names are used as native config key segments.
		if p.Codex != nil && strings.Contains(name, ".") {
			return errors.New("Codex MCP names cannot contain dots")
		}

		seen[name] = true
	}

	if p.OpenCode != nil {
		if p.OpenCode.Model == "" || strings.TrimSpace(p.OpenCode.Model) != p.OpenCode.Model {
			return errors.New("an OpenCode model ID is required")
		}

		switch p.OpenCode.API {
		case OpenAIResponses, OpenAIChatCompletions:
		default:
			return errors.New("unsupported OpenCode provider API")
		}
	}

	return nil
}
