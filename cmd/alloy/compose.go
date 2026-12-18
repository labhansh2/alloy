package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"slices"
	"time"

	"alloy/harness"
	"alloy/internal/provider/presets"
	"alloy/internal/serverdefinition"
	"alloy/mcp"
	"alloy/provider"
	"alloy/provider/anthropic"
	"alloy/provider/custom"
	"alloy/provider/deepseek"
	"alloy/provider/google"
	"alloy/provider/groq"
	"alloy/provider/openai"
	"alloy/provider/opencode"
	"alloy/provider/openrouter"
	"alloy/provider/vercel"
	"alloy/provider/xai"
	"alloy/server"
	"alloy/service"
)

func sortedKeys[V any](values map[string]V) []string { return slices.Sorted(maps.Keys(values)) }

func compose(cfg config) (*server.Server, error) {
	return composeWithOptions(cfg, nil)
}

func composeWithOptions(cfg config, options []server.Option) (*server.Server, error) {
	d, err := cfg.Definition.Resolve()
	if err != nil {
		return nil, err
	}

	if cfg.Account == "" {
		return nil, errors.New("private server identity is required")
	}

	options = append([]server.Option{
		server.WithName(cfg.Name),
		server.WithStorageNamespace(cfg.Account),
	}, options...)
	srv := server.New(options...)

	for _, name := range sortedKeys(d.Auth) {
		auth, err := declaredAuth(d.Auth[name])
		if err != nil {
			return nil, err
		}

		if err := srv.AddAuth(name, auth); err != nil {
			return nil, fmt.Errorf("auth profile %s: %w", name, err)
		}
	}

	for _, name := range sortedKeys(d.Resources) {
		r := d.Resources[name]

		auth, err := declaredAuth(*r.Auth)
		if err != nil {
			return nil, err
		}

		var limits serverdefinition.Limits
		if r.Limits != nil {
			limits = *r.Limits
		}

		timeout := time.Duration(limits.TimeoutSeconds) * time.Second

		switch r.Kind {
		case "http":
			config := service.HTTP{BaseURL: r.Endpoint, Auth: auth, Verify: r.Verify,
				Timeout: timeout, MaxRequestBytes: limits.MaxRequestBytes,
				MaxConcurrentRequests: limits.MaxConcurrentRequests,
			}
			if r.Request != nil {
				config.Request = *r.Request
			}

			err = srv.AddHTTP(name, config)
		case "mcp":
			err = srv.AddMCP(name, mcp.Config{URL: r.Endpoint, Auth: auth,
				Timeout: timeout, MaxRequestBytes: limits.MaxRequestBytes,
				MaxConcurrentRequests: limits.MaxConcurrentRequests,
			})
		case "provider":
			var p provider.Config

			switch r.Adapter {
			case presets.OpenAI:
				p = openai.Provider(openai.WithAuth(auth))
			case presets.Google:
				p = google.Provider(google.WithAuth(auth))
			case presets.Anthropic:
				p = anthropic.Provider(anthropic.WithAuth(auth))
			case presets.XAI:
				p = xai.Provider(xai.WithAuth(auth))
			case presets.OpenRouter:
				p = openrouter.Provider(openrouter.WithAuth(auth))
			case presets.Vercel:
				p = vercel.Provider(vercel.WithAuth(auth))
			case presets.OpenCodeZen:
				p = opencode.Provider(opencode.WithAuth(auth))
			case presets.OpenCodeGo:
				p = opencode.Go(opencode.WithAuth(auth))
			case presets.Groq:
				p = groq.Provider(groq.WithAuth(auth))
			case presets.DeepSeek:
				p = deepseek.Provider(deepseek.WithAuth(auth))
			default:
				p = custom.Provider(service.HTTP{BaseURL: r.Endpoint, Auth: auth})
			}

			p.Timeout, p.MaxRequestBytes = timeout, limits.MaxRequestBytes
			p.MaxConcurrentRequests = limits.MaxConcurrentRequests

			p.Verify = r.Verify
			if r.Request != nil {
				p.Request = *r.Request
			}

			err = srv.AddProvider(name, p)
		}

		if err != nil {
			return nil, fmt.Errorf("resource %s: %w", name, err)
		}
	}

	for _, name := range sortedKeys(d.HarnessProfiles) {
		if err := srv.AddHarnessProfile(name, nativeProfile(d.HarnessProfiles[name])); err != nil {
			return nil, fmt.Errorf("harness profile %s: %w", name, err)
		}
	}

	return srv, nil
}

func nativeProfile(profile serverdefinition.Harness) harness.Profile {
	data, _ := json.Marshal(profile)

	var result harness.Profile

	_ = json.Unmarshal(data, &result)

	return result
}

func declaredAuth(a serverdefinition.Auth) (service.Auth, error) {
	if a.Profile != "" {
		if a.Apply != nil {
			return service.Use(a.Profile, service.Header(a.Apply.Name)), nil
		}

		return service.Use(a.Profile), nil
	}

	switch a.Mode {
	case "none":
		return service.NoAuth{}, nil
	case "mcp_native":
		return mcp.NativeAuthorization{}, nil
	}

	source := service.Managed()
	if a.Source != nil && a.Source.Type == "environment" {
		source = service.Environment(a.Source.Env)
	}

	switch a.Driver {
	case "api_key":
		key := service.APIKey{Source: source}
		if a.Apply != nil {
			key.Header = a.Apply.Name
		}

		if a.Setup != nil {
			key.SetupURL = a.Setup.URL
		}

		return key, nil
	case "oauth":
		return service.OAuth{Source: source, Issuer: a.Issuer, AuthorizationURL: a.AuthorizationURL, TokenURL: a.TokenURL,
			ClientID: a.ClientID, RedirectURL: a.RedirectURL, Scopes: a.Scopes, Resource: a.Resource}, nil
	case openai.SIWCDriver:
		return openai.SIWCAuth(), nil
	case "mcp_oauth":
		return mcp.Authorization{Issuer: a.Issuer, ResourceMetadataURL: a.ResourceMetadataURL, ClientID: a.ClientID,
			RedirectURL: a.RedirectURL, Scopes: a.Scopes, IntrospectionURL: a.IntrospectionURL, IdentityFields: a.IdentityFields}, nil
	default:
		return nil, errors.New("unsupported authentication declaration")
	}
}
