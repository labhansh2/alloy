package mcp

import mcpauth "alloy/internal/mcp/auth"

// SetupRequirement is a sanitized, actionable discovery/setup requirement.
// Inspect Code with errors.As; it never carries unapproved issuer URLs/secrets.
type SetupRequirement = mcpauth.SetupRequirement

// NativeAuthorization selects MCP-native authentication negotiation. Only an
// initial initialize exchange may run without credentials until its response
// establishes public access or an OAuth setup requirement. Normal traffic never
// initiates interactive setup or replays an operation after authentication.
type NativeAuthorization struct{}

func (NativeAuthorization) AuthMethod() string { return "mcp_native" }
