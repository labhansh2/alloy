// Package google supplies Gemini Developer API authentication and native Google
// Gen AI SDK configuration. It does not wrap inference or support Vertex AI.
package google

import (
	"context"
	"net/http"

	"alloy/internal/provider/presets"
	"alloy/provider"
	"alloy/service"

	"google.golang.org/genai"
)

type Option = provider.Option

// WithAuth selects an explicit auth declaration; the default is a managed API key.
func WithAuth(auth service.Auth) Option { return provider.WithAuth(auth) }

// Provider registers the upstream with server-owned API-key authentication.
func Provider(options ...Option) provider.Config {
	return provider.FromPreset(presets.Google, options...)
}

// Client returns the native Gen AI SDK configured for an Alloy connection.
// Only the Alloy token is used locally; upstream Google credentials stay on the
// server. The backend, endpoint, and version are explicit to avoid ambient SDK
// settings. HTTP inference and streaming are supported, not Gemini Live.
func Client(ctx context.Context, connection provider.Connection) (*genai.Client, error) {
	return genai.NewClient(ctx, &genai.ClientConfig{
		Backend:    genai.BackendGeminiAPI,
		APIKey:     "alloy-gateway",
		HTTPClient: connection.HTTPClient(),
		HTTPOptions: genai.HTTPOptions{
			BaseURL:      connection.BaseURL(),
			APIVersion:   "v1beta",
			Headers:      http.Header{"Authorization": {"Bearer " + connection.Token()}},
			RetryOptions: &genai.HTTPRetryOptions{Attempts: genai.Ptr(int32(1))},
		},
	})
}
