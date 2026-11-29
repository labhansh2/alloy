// Package mcp describes native MCP connections, not an Alloy tool-call API.
package mcp

import (
	"context"
	"errors"
	"net/http"
	"time"
)

// Config registers one fixed Streamable HTTP MCP endpoint. Registration grants
// no access. Upstream processes and credential setup remain operator-owned.
type Config struct {
	URL string
	// Auth applies server-owned authentication. It must be concurrency-safe;
	// use a no-op callback for an explicitly unauthenticated upstream.
	Auth func(*http.Request) error
	// CheckAuth optionally checks credentials at startup, without interactive login.
	CheckAuth func(context.Context) error
	// Login performs explicit upstream setup before Run, never during requests.
	Login func(context.Context, LoginOptions) error
	// Timeout bounds each HTTP exchange, including SSE. Zero selects five minutes.
	Timeout time.Duration
	// MaxRequestBytes bounds buffered uploads. Zero selects 1 MiB.
	MaxRequestBytes int64
	// MaxConcurrentRequests includes streams. Zero selects 64; excess gets 503.
	MaxConcurrentRequests int
	// MaxSessions bounds session mappings across all clients. Zero selects 1024.
	MaxSessions int
	// SessionTTL bounds mapping lifetime from creation, not idle time. Zero
	// selects 30 minutes. Expired mappings return 404; clients must initialize again.
	SessionTTL time.Duration
}

// LoginOptions selects the integration's explicit setup method.
type LoginOptions struct {
	Method string
}

// Connection contains native MCP endpoint settings, never upstream credentials.
// Token retains all existing Alloy client grants; it is not a narrowed token.
type Connection struct {
	url   string
	token string
}

// NewConnection only packages settings; node.MCP performs an access check.
func NewConnection(url, token string) Connection {
	return Connection{url: url, token: token}
}

func (c Connection) URL() string { return c.url }

func (c Connection) Token() string { return c.token }

func (c Connection) String() string { return "mcp.Connection{credentials:redacted}" }

func (c Connection) GoString() string { return c.String() }

// HTTPClient returns a client that adds Alloy authentication to requests only
// for this exact endpoint. Native MCP SDKs can use it without custom RPC APIs.
// It rejects redirects and environment proxies. Callers own request deadlines
// and stream cleanup; there is no client-wide timeout cutting off SSE.
func (c Connection) HTTPClient() *http.Client {
	return &http.Client{
		Transport: connectionTransport{connection: c},
		CheckRedirect: func(*http.Request, []*http.Request) error {
			return errors.New("MCP redirects are not supported")
		},
	}
}

var nativeTransport = &http.Transport{Proxy: nil, IdleConnTimeout: 30 * time.Second}

type connectionTransport struct{ connection Connection }

func (t connectionTransport) RoundTrip(r *http.Request) (*http.Response, error) {
	if r.URL.String() != t.connection.url {
		return nil, errors.New("MCP client may only contact its configured Alloy endpoint")
	}

	r = r.Clone(r.Context())
	r.Header.Set("Authorization", "Bearer "+t.connection.token)

	return nativeTransport.RoundTrip(r)
}
