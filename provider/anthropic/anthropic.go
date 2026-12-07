// Package anthropic supplies Anthropic API-key authentication and native SDK
// configuration. It does not wrap inference or reuse Claude Code credentials.
package anthropic

import (
	"alloy/credentials"
	upstream "alloy/internal/http"
	"alloy/provider"
	"alloy/service"
	"context"

	native "github.com/anthropics/anthropic-sdk-go/v2"
	"github.com/anthropics/anthropic-sdk-go/v2/option"
)

// Managed uses an explicit encrypted record with no ambient environment fallback.
func Managed(store credentials.Store) (provider.Config, error) {
	key, err := upstream.NewKey(store, "X-Api-Key")
	if err != nil {
		return provider.Config{}, err
	}

	return provider.Config{BaseURL: "https://api.anthropic.com", Auth: key.Authenticate, CheckAuth: key.Check}, nil
}

func LoginAPIKey(ctx context.Context, store credentials.Store, value string) error {
	key, err := upstream.NewKey(store, "X-Api-Key")
	if err != nil {
		return err
	}

	return key.Login(ctx, value)
}

// Provider registers the Anthropic API using ANTHROPIC_API_KEY on the server.
// Construction reads no credentials. Preflight checks local configuration, not
// remote entitlement or key validity. Browser/Claude subscription login and
// credential persistence are not implemented.
type Option func(*settings)
type settings struct {
	auth    service.Auth
	authSet bool
}

// WithAuth opts into shared declarative authentication, without environment fallback.
func WithAuth(auth service.Auth) Option { return func(s *settings) { s.auth = auth; s.authSet = true } }

func Provider(options ...Option) provider.Config {
	s := settings{}
	for _, option := range options {
		option(&s)
	}

	if s.authSet {
		config := provider.FromHTTP(service.HTTP{BaseURL: "https://api.anthropic.com", Auth: s.auth})
		config.AuthPolicy = service.Policy{Methods: []string{"api_key", "custom"}, APIKeyHeader: "X-Api-Key", SetupURL: "https://console.anthropic.com/settings/keys"}

		return config
	}

	key := upstream.NewEnvironmentKey("X-Api-Key", "ANTHROPIC_API_KEY")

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
