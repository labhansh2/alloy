// Package opencode renders native OpenCode V2 configuration for an Alloy profile.
package opencode

import (
	"encoding/json"
	"errors"

	"alloy/harness"
)

// TokenEnv is the variable the native process must receive with the resolved
// Alloy client token. Config only emits a reference to the variable.
const TokenEnv = "ALLOY_CLIENT_TOKEN"

// Config renders JSON suitable for an opencode.json file. The caller chooses
// the workspace and launches OpenCode with TokenEnv set. No files are written.
func Config(connection harness.Connection) ([]byte, error) {
	profile := connection.Profile
	if profile.OpenCode == nil {
		return nil, errors.New("an OpenCode harness profile is required")
	}

	if err := profile.Validate(); err != nil {
		return nil, err
	}

	if connection.Provider.BaseURL() == "" {
		return nil, errors.New("missing OpenCode provider connection")
	}

	options := profile.OpenCode

	adapter := "@opencode/ai/providers/openai-compatible/responses"
	if options.API == harness.OpenAIChatCompletions {
		adapter = "@opencode/ai/providers/openai-compatible"
	}

	config := map[string]any{
		"$schema": "https://opencode.ai/config.json",
		"model":   "alloy/" + options.Model,
		"providers": map[string]any{
			"alloy": map[string]any{
				"name":     "Alloy",
				"env":      []string{TokenEnv},
				"package":  adapter,
				"settings": map[string]string{"baseURL": connection.Provider.BaseURL()},
				"models":   map[string]any{options.Model: map[string]string{"name": options.Model}},
			},
		},
	}

	if len(profile.MCP) > 0 {
		servers := make(map[string]any, len(profile.MCP))
		for _, name := range profile.MCP {
			endpoint := connection.MCP[name].URL()
			if endpoint == "" {
				return nil, errors.New("missing OpenCode MCP connection")
			}

			servers[name] = map[string]any{
				"type": "remote", "url": endpoint, "oauth": false,
				"headers": map[string]string{"Authorization": "Bearer {env:" + TokenEnv + "}"},
			}
		}

		config["mcp"] = map[string]any{"servers": servers}
	}

	return json.MarshalIndent(config, "", "  ")
}
