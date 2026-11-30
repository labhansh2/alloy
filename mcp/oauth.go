package mcp

import (
	"context"

	"alloy/credentials"
	mcpauth "alloy/internal/mcp/auth"
)

// OAuthConfig describes upstream OAuth for an existing Streamable HTTP server.
// Use a separate Store record per resource and account.
type OAuthConfig struct {
	URL   string
	Store credentials.Store
	// Issuer explicitly approves an authorization server. By default, discovery
	// only accepts a single same-origin issuer advertised by the resource.
	Issuer string
	// ResourceMetadataURL overrides the path-based protected-resource metadata URL.
	// It must be on the resource origin.
	ResourceMetadataURL string
	// ClientID and RedirectURL select a pre-registered public client. Otherwise,
	// Alloy uses dynamic client registration and retains the loopback redirect.
	ClientID    string
	RedirectURL string
	// Scopes optionally sets the requested scopes; empty lets the upstream
	// choose its defaults. Scope names are supplied without spaces.
	Scopes []string
	// TokenEnv optionally names a server-only bearer token override.
	TokenEnv string
	// IntrospectionURL optionally checks saved tokens during explicit login.
	// The endpoint must support public-client introspection.
	IntrospectionURL string
	// IdentityFields optionally pins string fields supplied in token responses.
	// These are upstream assertions, not verified OIDC identities.
	IdentityFields []string
}

// OAuth builds a Config with server-owned OAuth authorization-code/PKCE login
// and locked credential refresh. Construction performs no I/O. Discovery and
// browser consent happen during explicit server login, never in the gateway.
func OAuth(config OAuthConfig) (Config, error) {
	manager, err := mcpauth.New(mcpauth.Config{
		URL:                 config.URL,
		Store:               config.Store,
		Issuer:              config.Issuer,
		ResourceMetadataURL: config.ResourceMetadataURL,
		ClientID:            config.ClientID,
		RedirectURL:         config.RedirectURL,
		Scopes:              config.Scopes,
		TokenEnv:            config.TokenEnv,
		IntrospectionURL:    config.IntrospectionURL,
		IdentityFields:      config.IdentityFields,
	})
	if err != nil {
		return Config{}, err
	}

	return Config{
		URL: config.URL, Auth: manager.Authenticate, CheckAuth: manager.Check,
		Login: func(ctx context.Context, options LoginOptions) error {
			return manager.Login(ctx, options.Method)
		},
	}, nil
}
