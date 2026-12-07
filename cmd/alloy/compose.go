package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"slices"
	"time"

	"alloy/harness"
	"alloy/internal/serverdefinition"
	"alloy/mcp"
	"alloy/provider"
	"alloy/provider/anthropic"
	"alloy/provider/google"
	"alloy/provider/openai"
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

	options = append([]server.Option{server.WithName(cfg.Account)}, options...)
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

		var (
			timeout  time.Duration
			maxBytes int64
		)

		if r.Limits != nil {
			timeout = time.Duration(r.Limits.TimeoutSeconds) * time.Second
			maxBytes = r.Limits.MaxRequestBytes
		}

		switch r.Kind {
		case "http":
			err = srv.AddHTTP(name, service.HTTP{BaseURL: r.Endpoint, Auth: auth, Timeout: timeout, MaxRequestBytes: maxBytes})
		case "mcp":
			err = srv.AddMCP(name, mcp.Config{URL: r.Endpoint, Authentication: auth, Timeout: timeout, MaxRequestBytes: maxBytes})
		case "provider":
			var p provider.Config

			switch r.Adapter {
			case "openai":
				p = openai.Provider(openai.WithAuth(auth))
			case "google":
				p = google.Provider(google.WithAuth(auth))
			case "anthropic":
				p = anthropic.Provider(anthropic.WithAuth(auth))
			}

			p.Timeout, p.MaxRequestBytes = timeout, maxBytes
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
	case "openai":
		return openai.Browser{}, nil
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
	case "mcp_oauth":
		return mcp.Authorization{Issuer: a.Issuer, ResourceMetadataURL: a.ResourceMetadataURL, ClientID: a.ClientID,
			RedirectURL: a.RedirectURL, Scopes: a.Scopes, IntrospectionURL: a.IntrospectionURL, IdentityFields: a.IdentityFields}, nil
	default:
		return nil, errors.New("unsupported authentication declaration")
	}
}
