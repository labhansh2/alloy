// Package openai supplies API-key authentication and native SDK configuration
// for the OpenAI API.
package openai

import (
	"alloy/internal/provider/openaicompat"
	"alloy/internal/provider/presets"
	"alloy/provider"
	"alloy/service"

	native "github.com/openai/openai-go/v3"
)

type Option = provider.Option

// WithAuth selects an explicit auth declaration; the default is a managed API key.
func WithAuth(auth service.Auth) Option { return provider.WithAuth(auth) }

// Provider registers the OpenAI API with server-owned API-key authentication.
func Provider(options ...Option) provider.Config {
	return provider.FromPreset(presets.OpenAI, options...)
}

// Client configures the native SDK with Alloy authority.
func Client(connection provider.Connection) native.Client {
	return openaicompat.Client(connection.BaseURL(), connection.Token(), connection.HTTPClient())
}
