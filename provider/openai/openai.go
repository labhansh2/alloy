// Package openai supplies OpenAI authentication and native SDK configuration.
// It does not wrap the inference API or maintain a model catalog.
package openai

import (
	"context"

	engine "alloy/internal/provider"
	"alloy/provider"
	"alloy/service"

	native "github.com/openai/openai-go/v3"
	"github.com/openai/openai-go/v3/option"
)

type settings struct {
	account            string
	disableEnvironment bool
	auth               service.Auth
	authSet            bool
}

type Option func(*settings)

// WithAccount selects a separate credential slot. The legacy ChatGPT flow also
// pins verified identity; declarative API-key slots do not assert key ownership.
func WithAccount(name string) Option { return func(s *settings) { s.account = name } }

// WithoutEnvironmentCredentials disables fallback to OPENAI_API_KEY.
func WithoutEnvironmentCredentials() Option { return func(s *settings) { s.disableEnvironment = true } }

// WithAuth selects declarative API-key or Browser authentication. The adapter owns
// bearer application/defaults. Omit it to retain the legacy ChatGPT/key flow.
func WithAuth(auth service.Auth) Option { return func(s *settings) { s.auth = auth; s.authSet = true } }

func authentication(options []Option) *engine.OpenAI {
	s := settings{account: "default"}
	for _, option := range options {
		option(&s)
	}

	return engine.NewOpenAI(s.account, s.disableEnvironment)
}

// Provider constructs lazy server-owned auth. Saved credentials take precedence
// over the explicitly enabled environment fallback. Login is never automatic.
func Provider(options ...Option) provider.Config {
	s := settings{}
	for _, option := range options {
		option(&s)
	}

	if s.authSet {
		config := provider.FromHTTP(service.HTTP{BaseURL: "https://api.openai.com/v1", Auth: s.auth})
		config.AuthPolicy = service.Policy{Methods: []string{"api_key", "openai", "custom"}, APIKeyHeader: "Authorization", SetupURL: "https://platform.openai.com/api-keys", Account: s.account}

		return config
	}

	m := authentication(options)

	return provider.Config{BaseURL: "https://api.openai.com/v1", Auth: m.Authenticate, CheckAuth: m.Check,
		Login: func(ctx context.Context, options provider.LoginOptions) error { return m.Login(ctx, options.Method) }}
}

// LoginAPIKey saves a protected key without overwriting a ChatGPT registration.
// Callers must not supply secrets through command-line arguments or logs.
func LoginAPIKey(ctx context.Context, key string, options ...Option) error {
	return authentication(options).LoginAPIKey(ctx, key)
}

// Logout removes local credentials, not upstream tokens or environment keys.
func Logout(ctx context.Context, options ...Option) error { return authentication(options).Logout(ctx) }

// Client configures the native SDK with Alloy authority, not upstream secrets.
func Client(connection provider.Connection) native.Client {
	return native.NewClient(option.WithBaseURL(connection.BaseURL()), option.WithAPIKey(connection.Token()),
		option.WithHTTPClient(connection.HTTPClient()), option.WithMaxRetries(0), option.WithOrganization(""), option.WithProject(""))
}
