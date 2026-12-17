package provider

import (
	"alloy/internal/provider/presets"
	"alloy/service"
	"net/http"
)

// Option selects authentication for a built-in provider preset.
type Option func(*service.Auth)

// WithAuth replaces the preset's default managed API-key declaration.
func WithAuth(auth service.Auth) Option { return func(selected *service.Auth) { *selected = auth } }

// FromPreset maps a built-in preset's defaults into a public declaration.
// Names are the catalog adapter IDs, such as "openai" or "openrouter".
// An unknown name is a programming error and panics.
func FromPreset(name string, options ...Option) Config {
	preset, ok := presets.Lookup(name)
	if !ok {
		panic("unknown built-in provider preset")
	}

	var auth service.Auth
	for _, option := range options {
		option(&auth)
	}

	if auth == nil {
		auth = service.APIKey{}
	}

	config := Config{HTTP: service.HTTP{BaseURL: preset.Endpoint, Auth: auth}}
	config.AuthPolicy = service.Policy{APIKeyHeader: preset.APIKeyHeader, SetupURL: preset.SetupURL}
	if name == presets.Google {
		config.PrepareRequest = func(r *http.Request) {
			query := r.URL.Query()
			query.Del("key")
			query.Del("access_token")
			r.URL.RawQuery = query.Encode()
			r.Header.Del("X-Goog-User-Project")
		}
	}

	return config
}
