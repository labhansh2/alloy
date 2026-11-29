// Package notion connects Alloy to Notion's hosted MCP, without hosting a
// Notion server or wrapping its tools. Authentication stays server-side.
package notion

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"os"
	"time"

	"alloy/credentials"
	"alloy/mcp"
	"alloy/provider"
)

const endpoint = "https://mcp.notion.com/mcp"

const setupGuidance = "Notion MCP authentication required: run explicit browser login, or set server-only NOTION_MCP_TOKEN to a dedicated MCP token (eligible workspace owners: https://developers.notion.com/guides/mcp/get-started-with-mcp). Ordinary Notion integration tokens are not MCP tokens"

// MCP configures the hosted endpoint with explicit browser setup, encrypted
// persistence through store, and serialized token refresh. A supplied
// NOTION_MCP_TOKEN takes precedence and bypasses managed storage/browser login.
// Store construction and network/credential access remain lazy until setup/use.
func MCP(store credentials.Store) mcp.Config {
	m := newManager(store)
	return mcp.Config{URL: endpoint, Auth: m.authenticate, CheckAuth: m.check, Login: m.login}
}

type manager struct {
	store    credentials.Store
	origin   string
	endpoint string
	client   *http.Client
	env      func(string) string
	output   func(string)
	browser  func(context.Context, string) error
}

func newManager(store credentials.Store) *manager {
	return &manager{
		store: store, origin: "https://mcp.notion.com", endpoint: endpoint,
		client: &http.Client{
			Transport: originTransport{origin: "https://mcp.notion.com", base: &http.Transport{Proxy: nil, IdleConnTimeout: 30 * time.Second, TLSHandshakeTimeout: 10 * time.Second}},
			Timeout:   30 * time.Second,
			CheckRedirect: func(*http.Request, []*http.Request) error {
				return errors.New("Notion OAuth redirects are not supported")
			},
		},
		env:     os.Getenv,
		output:  func(message string) { fmt.Fprintln(os.Stderr, message) },
		browser: openBrowser,
	}
}

func (m *manager) environmentAuth() (provider.Authenticator, bool, error) {
	value := m.env("NOTION_MCP_TOKEN")
	if value == "" {
		return nil, false, nil
	}

	auth, err := provider.BearerToken(value)
	if err != nil {
		return nil, true, errors.New("NOTION_MCP_TOKEN must be a nonempty printable bearer token without whitespace")
	}

	return auth, true, nil
}

func (m *manager) check(ctx context.Context) error {
	if _, present, err := m.environmentAuth(); present {
		return err
	}

	_, err := m.token(ctx)

	return err
}

func (m *manager) authenticate(r *http.Request) error {
	if r.URL.String() != m.endpoint {
		return errors.New("Notion credentials may only be sent to its configured MCP endpoint")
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
	origin string
	base   http.RoundTripper
}

func (t originTransport) RoundTrip(r *http.Request) (*http.Response, error) {
	u, err := url.Parse(t.origin)
	if err != nil || r.URL.Scheme != u.Scheme || r.URL.Host != u.Host || r.URL.User != nil {
		return nil, errors.New("Notion OAuth request outside approved origin")
	}

	return t.base.RoundTrip(r)
}
