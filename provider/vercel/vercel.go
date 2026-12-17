// Package vercel supplies server-side registration and native SDK settings for Vercel AI Gateway.
package vercel

import (
	"alloy/internal/provider/openaicompat"
	"alloy/internal/provider/presets"
	"alloy/provider"
	"alloy/service"

	native "github.com/openai/openai-go/v3"
)

type Option = provider.Option

// WithAuth selects an API-key declaration or a reference to a shared API key.
func WithAuth(auth service.Auth) Option { return provider.WithAuth(auth) }

// Provider registers Vercel AI Gateway with a managed API key by default.
func Provider(options ...Option) provider.Config {
	return provider.FromPreset(presets.Vercel, options...)
}

// Client configures the OpenAI SDK with the Alloy connection's URL and token.
func Client(connection provider.Connection) native.Client {
	return openaicompat.Client(connection.BaseURL(), connection.Token(), connection.HTTPClient())
}
