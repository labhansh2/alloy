// Package anthropic supplies Anthropic API-key authentication and native SDK
// configuration. It does not wrap inference or reuse Claude Code credentials.
package anthropic

import (
	"alloy/internal/provider/presets"
	"alloy/provider"
	"alloy/service"

	native "github.com/anthropics/anthropic-sdk-go/v2"
	"github.com/anthropics/anthropic-sdk-go/v2/option"
)

type Option = provider.Option

// WithAuth selects an explicit auth declaration; the default is a managed API key.
func WithAuth(auth service.Auth) Option { return provider.WithAuth(auth) }

// Provider registers the upstream with server-owned API-key authentication.
func Provider(options ...Option) provider.Config {
	return provider.FromPreset(presets.Anthropic, options...)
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
