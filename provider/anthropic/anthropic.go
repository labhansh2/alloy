// Package anthropic supplies Anthropic API-key authentication and native SDK
// configuration. It does not wrap inference or reuse Claude Code credentials.
package anthropic

import (
	"alloy/credentials"
	httpauth "alloy/internal/http"
	"alloy/provider"
	"context"

	native "github.com/anthropics/anthropic-sdk-go/v2"
	"github.com/anthropics/anthropic-sdk-go/v2/option"
)

// Managed uses an explicit encrypted record with no ambient environment fallback.
func Managed(store credentials.Store) (provider.Config, error) {
	key, err := httpauth.NewKey(store, "X-Api-Key")
	if err != nil {
		return provider.Config{}, err
	}

	return provider.Config{BaseURL: "https://api.anthropic.com", Auth: key.Authenticate, CheckAuth: key.Check}, nil
}

func LoginAPIKey(ctx context.Context, store credentials.Store, value string) error {
	key, err := httpauth.NewKey(store, "X-Api-Key")
	if err != nil {
		return err
	}

	return key.Login(ctx, value)
}

// Provider registers the Anthropic API using ANTHROPIC_API_KEY on the server.
// Construction reads no credentials. Preflight checks local configuration, not
// remote entitlement or key validity. Browser/Claude subscription login and
// credential persistence are not implemented.
func Provider() provider.Config {
	key := httpauth.NewEnvironmentKey("X-Api-Key", "ANTHROPIC_API_KEY")

	return provider.Config{
		BaseURL:   "https://api.anthropic.com",
		Auth:      key.Authenticate,
		CheckAuth: key.Check,
	}
}

// Client returns the native Anthropic SDK configured for an Alloy connection.
// Environment credentials, profiles, endpoint overrides, and custom headers are
// not inherited. The SDK sends only Alloy authority to the gateway and supplies
// its normal API-version header. The server injects the upstream API key.
func Client(connection provider.Connection) native.Client {
	return native.NewClient(
		option.WithoutEnvironmentDefaults(),
		option.WithBaseURL(connection.BaseURL()),
		option.WithAuthToken(connection.Token()),
		option.WithHTTPClient(connection.HTTPClient()),
		option.WithMaxRetries(0),
	)
}
