// Package opencode supplies server-side registration and native SDK settings for OpenCode Console inference.
package opencode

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

// Provider registers OpenCode Console inference with a managed API key by default.
func Provider(options ...Option) provider.Config {
	return provider.FromPreset(presets.OpenCodeZen, options...)
}

// Go registers the OpenCode Go plan with its separate upstream URL.
// Provider registers the pay-as-you-go Console (Zen) service.
func Go(options ...Option) provider.Config {
	return provider.FromPreset(presets.OpenCodeGo, options...)
}

// Client configures the OpenAI SDK with the Alloy connection's URL and token.
func Client(connection provider.Connection) native.Client {
	return openaicompat.Client(connection.BaseURL(), connection.Token(), connection.HTTPClient())
}
