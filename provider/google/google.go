// Package google supplies Gemini Developer API authentication and native Google
// Gen AI SDK configuration. It does not wrap inference or support Vertex AI.
package google

import (
	"alloy/credentials"
	"context"
	"net/http"

	upstream "alloy/internal/http"
	"alloy/provider"
	"alloy/service"

	"google.golang.org/genai"
)

// Managed uses an explicit encrypted record with no ambient environment fallback.
func Managed(store credentials.Store) (provider.Config, error) {
	key, err := upstream.NewKey(store, "X-Goog-Api-Key")
	if err != nil {
		return provider.Config{}, err
	}

	return configuration(key.Check, key.Authenticate), nil
}

func LoginAPIKey(ctx context.Context, store credentials.Store, value string) error {
	key, err := upstream.NewKey(store, "X-Goog-Api-Key")
	if err != nil {
		return err
	}

	return key.Login(ctx, value)
}

// Provider registers the Gemini Developer API using a server-side API key.
// GOOGLE_API_KEY takes precedence over GEMINI_API_KEY. Keys are read lazily;
// preflight checks local configuration, not remote entitlement or key validity.
// Browser login, credential persistence, and Vertex AI are not implemented.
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
		config := provider.FromHTTP(service.HTTP{BaseURL: "https://generativelanguage.googleapis.com", Auth: s.auth})
		config.AuthPolicy = service.Policy{Methods: []string{"api_key", "custom"}, APIKeyHeader: "X-Goog-Api-Key", SetupURL: "https://aistudio.google.com/apikey"}
		config.PrepareRequest = prepareRequest

		return config
	}

	key := upstream.NewEnvironmentKey(
		"X-Goog-Api-Key",
		"GOOGLE_API_KEY", "GEMINI_API_KEY",
	)

	return configuration(key.Check, key.Authenticate)
}

func configuration(check func(context.Context) error, authenticate func(*http.Request) error) provider.Config {
	return provider.Config{
		BaseURL:   "https://generativelanguage.googleapis.com",
		CheckAuth: check,
		Auth: func(request *http.Request) error {
			// Gemini also accepts query credentials. Never let caller credentials
			// select upstream authority or billing instead of the server's key.
			prepareRequest(request)

			return authenticate(request)
		},
	}
}

func prepareRequest(request *http.Request) {
	query := request.URL.Query()
	query.Del("key")
	query.Del("access_token")
	request.URL.RawQuery = query.Encode()
	request.Header.Del("X-Goog-User-Project")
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
