// Package auth implements upstream OAuth for Streamable HTTP MCP connections.
package auth

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/url"
	"os"
	"slices"
	"strings"
	"time"

	"alloy/credentials"
	"alloy/internal/httpauth"
)

var errLoginRequired = errors.New("MCP OAuth authentication required; run explicit server login")

type Config struct {
	URL                 string
	Store               credentials.Store
	Issuer              string
	ResourceMetadataURL string
	ClientID            string
	RedirectURL         string
	Scopes              []string
	TokenEnv            string
	IntrospectionURL    string
	IdentityFields      []string
}

type Manager struct {
	config         Config
	endpoint       string
	resourceOrigin string
	client         *http.Client
	env            func(string) string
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
			Transport: originTransport{origins: []string{resourceOrigin, issuerOrigin}, base: &http.Transport{
				IdleConnTimeout: 30 * time.Second, TLSHandshakeTimeout: 10 * time.Second,
			}},
			Timeout: 30 * time.Second,
			CheckRedirect: func(*http.Request, []*http.Request) error {
				return errors.New("MCP OAuth redirects are not supported")
			},
		},
		env:     os.Getenv,
		output:  func(message string) { fmt.Fprintln(os.Stderr, message) },
		browser: openBrowser,
	}, nil
}

func (m *Manager) environmentAuth() (func(*http.Request) error, bool, error) {
	if m.config.TokenEnv == "" {
		return nil, false, nil
	}

	value := m.env(m.config.TokenEnv)
	if value == "" {
		return nil, false, nil
	}

	auth, err := httpauth.BearerToken(value)
	if err != nil {
		return nil, true, fmt.Errorf("%s must contain a printable bearer token without whitespace", m.config.TokenEnv)
	}

	return auth, true, nil
}

func (m *Manager) Check(ctx context.Context) error {
	if _, present, err := m.environmentAuth(); present {
		return err
	}

	_, err := m.token(ctx)

	return err
}

func (m *Manager) Authenticate(r *http.Request) error {
	if r.URL.String() != m.endpoint {
		return errors.New("MCP credentials may only be sent to the configured resource")
	}

	if auth, present, err := m.environmentAuth(); present {
		if err != nil {
			return err
		}

		return auth(r)
	}

	token, err := m.token(r.Context())
	if err != nil {
		return err
	}

	r.Header.Set("Authorization", "Bearer "+token)

	return nil
}

type originTransport struct {
	origins []string
	base    http.RoundTripper
}

func (t originTransport) RoundTrip(r *http.Request) (*http.Response, error) {
	if !slices.Contains(t.origins, origin(r.URL)) || r.URL.User != nil {
		return nil, errors.New("MCP OAuth request outside approved origins")
	}

	return t.base.RoundTrip(r)
}

func origin(u *url.URL) string {
	return u.Scheme + "://" + u.Host
}

func parseURL(value string) (*url.URL, error) {
	u, err := url.Parse(value)
	if err != nil || u.Hostname() == "" || u.User != nil || u.RawQuery != "" || u.ForceQuery || u.Fragment != "" {
		return nil, errors.New("invalid OAuth URL")
	}

	ip := net.ParseIP(u.Hostname())
	if u.Scheme != "https" && !(u.Scheme == "http" && ip != nil && ip.IsLoopback()) {
		return nil, errors.New("OAuth URLs require HTTPS or literal loopback HTTP")
	}

	return u, nil
}

func sameOrigin(value, approved string) bool {
	u, err := parseURL(value)
	return err == nil && origin(u) == approved
}
