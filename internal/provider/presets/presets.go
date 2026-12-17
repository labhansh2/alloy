// Package presets describes the fixed upstreams shared by the Go adapters and
// the versioned server definition validator.
package presets

import (
	"maps"
	"slices"
	"time"

	upstream "alloy/internal/http"
)

const (
	OpenAI         = "openai"
	OpenAIEndpoint = "https://api.openai.com/v1"

	OpenAISIWCDriver = "openai_siwc"
	Anthropic        = "anthropic"
	Google           = "google"
	XAI              = "xai"
	OpenRouter       = "openrouter"
	Vercel           = "vercel"
	OpenCodeZen      = "opencode-zen"
	OpenCodeGo       = "opencode-go"
	Groq             = "groq"
	DeepSeek         = "deepseek"
)

type Preset struct {
	Endpoint     string
	APIKeyHeader string
	SetupURL     string
	Request      upstream.RequestPolicy
}

var builtins = map[string]Preset{
	OpenAI:    {Endpoint: OpenAIEndpoint, APIKeyHeader: "Authorization", SetupURL: "https://platform.openai.com/api-keys"},
	Anthropic: {Endpoint: "https://api.anthropic.com", APIKeyHeader: "X-Api-Key", SetupURL: "https://console.anthropic.com/settings/keys"},
	Google: {
		Endpoint: "https://generativelanguage.googleapis.com", APIKeyHeader: "X-Goog-Api-Key", SetupURL: "https://aistudio.google.com/apikey",
		Request: upstream.RequestPolicy{StripHeaders: []string{"X-Goog-User-Project"}, StripQuery: []string{"key", "access_token"}},
	},
	XAI:         {Endpoint: "https://api.x.ai/v1", APIKeyHeader: "Authorization", SetupURL: "https://console.x.ai/"},
	OpenRouter:  {Endpoint: "https://openrouter.ai/api/v1", APIKeyHeader: "Authorization", SetupURL: "https://openrouter.ai/keys"},
	Vercel:      {Endpoint: "https://ai-gateway.vercel.sh/v1", APIKeyHeader: "Authorization", SetupURL: "https://vercel.com/ai-gateway"},
	OpenCodeZen: {Endpoint: "https://opencode.ai/inference/openai/v1", APIKeyHeader: "Authorization", SetupURL: "https://opencode.ai/console"},
	OpenCodeGo:  {Endpoint: "https://opencode.ai/inference/go/openai/v1", APIKeyHeader: "Authorization", SetupURL: "https://opencode.ai/console"},
	Groq:        {Endpoint: "https://api.groq.com/openai/v1", APIKeyHeader: "Authorization", SetupURL: "https://console.groq.com/keys"},
	DeepSeek:    {Endpoint: "https://api.deepseek.com", APIKeyHeader: "Authorization", SetupURL: "https://platform.deepseek.com/api_keys"},
}

func Names() []string { return slices.Sorted(maps.Keys(builtins)) }

func Lookup(name string) (Preset, bool) {
	preset, ok := builtins[name]
	preset.Request.SetHeaders = maps.Clone(preset.Request.SetHeaders)
	preset.Request.StripHeaders = slices.Clone(preset.Request.StripHeaders)
	preset.Request.StripQuery = slices.Clone(preset.Request.StripQuery)

	return preset, ok
}

// OpenAISIWCAuth returns the declarative Sign in with ChatGPT OAuth policy.
// The returned configuration owns its nested policy and slices.
func OpenAISIWCAuth() upstream.OAuthProfileConfig {
	const issuer = "https://auth.openai.com"

	policy := &upstream.OAuthPolicy{
		Method: OpenAISIWCDriver,
		Dynamic: &upstream.OAuthDynamicClient{
			CallbackPath:    "/auth/callback",
			InitialClientID: "dynamic_agent_client",
			AgentHintParam:  "agent_name_hint",
			AgentHint:       "Alloy",
		},
		Identity: &upstream.OAuthIdentity{
			JWKSURL:     issuer + "/.well-known/jwks.json",
			HostIDParam: "ext_agent_host_id",
		},
		RequiredScopes: []string{"resource.invoke", "chatgpt.tokens.use.direct"},
		Token: upstream.OAuthTokenPolicy{
			MaxLifetime:          time.Hour,
			RequireExpiry:        true,
			RequireRefreshToken:  true,
			RequireRotation:      true,
			RequireScopeResponse: true,
		},
		AllowedRequests: []upstream.OAuthRequest{
			{Method: "GET", Path: "/v1/models"},
			{Method: "POST", Path: "/v1/responses"},
		},
		RetainRegistration: true,
	}

	return upstream.OAuthProfileConfig{
		Issuer:           issuer,
		AuthorizationURL: issuer + "/api/accounts/authorize",
		TokenURL:         issuer + "/api/accounts/oauth/token",
		Resource:         OpenAIEndpoint,
		Scopes:           []string{"openid", "profile", "email", "offline_access", "resource.invoke", "chatgpt.tokens.use.direct"},
		Policy:           policy,
	}
}
