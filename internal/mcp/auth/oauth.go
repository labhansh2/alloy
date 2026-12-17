// Package auth implements upstream OAuth for Streamable HTTP MCP connections.
package auth

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"os"
	"slices"
	"strings"
	"time"

	"alloy/credentials"
	upstream "alloy/internal/http"
)

var errLoginRequired = fmt.Errorf("MCP OAuth authentication required; run explicit server login: %w", upstream.ErrLoginRequired)

type Config struct {
	URL                 string
	Store               credentials.Store
	Issuer              string
	ResourceMetadataURL string
	ClientID            string
	RedirectURL         string
	Scopes              []string
	IntrospectionURL    string
	IdentityFields      []string
}

type Manager struct {
	config         Config
	endpoint       string
	resourceOrigin string
	client         *http.Client
	output         func(string)
	browser        func(context.Context, string) error
}

func New(config Config) (*Manager, error) {
	resource, err := parseURL(config.URL)
	if err != nil {
		return nil, errors.New("invalid MCP OAuth resource URL")
	}

	resourceOrigin := origin(resource)
	issuerOrigin := resourceOrigin

	if config.Issuer != "" {
		issuer, err := parseURL(config.Issuer)
		if err != nil || (resource.Scheme == "https" && issuer.Scheme != "https") {
			return nil, errors.New("invalid MCP OAuth issuer URL")
		}

		issuerOrigin = origin(issuer)
	}

	if config.Store == nil {
		return nil, errors.New("MCP OAuth requires a credential store")
	}

	if (config.ClientID != "" || config.RedirectURL != "") && (config.ClientID == "" || !validRedirect(config.RedirectURL)) {
		return nil, errors.New("a registered MCP OAuth client requires both ClientID and a fixed loopback RedirectURL")
	}

	if config.ResourceMetadataURL != "" && !sameOrigin(config.ResourceMetadataURL, resourceOrigin) {
		return nil, errors.New("MCP resource metadata must use the resource origin")
	}

	if config.IntrospectionURL != "" && !sameOrigin(config.IntrospectionURL, issuerOrigin) {
		return nil, errors.New("MCP OAuth introspection must use the approved issuer origin")
	}

	for _, scope := range config.Scopes {
		if scope == "" || strings.ContainsAny(scope, " \t\r\n") {
			return nil, errors.New("MCP OAuth scopes must be nonempty and contain no whitespace")
		}
	}

	config.Scopes = slices.Clone(config.Scopes)
	config.IdentityFields = slices.Clone(config.IdentityFields)

	return &Manager{
		config: config, endpoint: config.URL, resourceOrigin: resourceOrigin,
		client: &http.Client{
			Transport:     upstream.Origins(upstream.Transport(30*time.Second), resourceOrigin, issuerOrigin),
			Timeout:       30 * time.Second,
			CheckRedirect: upstream.RejectRedirect,
		},
		output:  func(message string) { fmt.Fprintln(os.Stderr, message) },
		browser: upstream.OpenBrowser,
	}, nil
}

func (m *Manager) Check(ctx context.Context) error {
	_, err := m.token(ctx)

	return err
}

// Inspect reads local state only; unlike Check it never renews credentials.
func (m *Manager) Inspect(ctx context.Context) (string, error) {
	state := "setup_required"

	err := m.config.Store.WithRecord(ctx, func(r credentials.Record) error {
		saved, err := m.load(r)
		if err != nil {
			return err
		}

		if saved.Token != nil {
			if saved.Token.Valid() {
				state = "ready"
			} else if saved.Token.RefreshToken != "" {
				state = "renewal_required"
			}
		}

		return nil
	})
	if err != nil {
		return "unavailable", err
	}

	return state, nil
}

func (m *Manager) Authenticate(r *http.Request) error {
	if r.URL.String() != m.endpoint {
		return errors.New("MCP credentials may only be sent to the configured resource")
	}

	token, err := m.token(r.Context())
	if err != nil {
		return err
	}

	r.Header.Set("Authorization", "Bearer "+token)

	return nil
}

func origin(u *url.URL) string {
	return upstream.Origin(u)
}

func parseURL(value string) (*url.URL, error) {
	return upstream.URL(value)
}

func sameOrigin(value, approved string) bool {
	u, err := parseURL(value)
	return err == nil && origin(u) == approved
}
