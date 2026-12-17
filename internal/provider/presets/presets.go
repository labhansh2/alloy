// Package presets describes the fixed upstreams shared by the Go adapters and
// the versioned server definition validator.
package presets

import (
	"maps"
	"slices"

	upstream "alloy/internal/http"
)

const (
	OpenAI      = "openai"
	Anthropic   = "anthropic"
	Google      = "google"
	XAI         = "xai"
	OpenRouter  = "openrouter"
	Vercel      = "vercel"
	OpenCodeZen = "opencode-zen"
	OpenCodeGo  = "opencode-go"
	Groq        = "groq"
	DeepSeek    = "deepseek"
)

type Preset struct {
	Endpoint     string
	APIKeyHeader string
	SetupURL     string
	Request      upstream.RequestPolicy
}

var builtins = map[string]Preset{
	OpenAI:    {Endpoint: "https://api.openai.com/v1", APIKeyHeader: "Authorization", SetupURL: "https://platform.openai.com/api-keys"},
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
