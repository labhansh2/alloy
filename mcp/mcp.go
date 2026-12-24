// Package mcp describes native MCP connections, not an Alloy tool-call API.
package mcp

import (
	"net/http"
	"time"

	upstream "alloy/internal/http"
	"alloy/service"
)

// Config registers one Streamable HTTP URL or one trusted stdio command.
// Registration grants no access and never launches a subprocess.
type Config struct {
	URL string
	// Auth defaults to NativeAuthorization for URL and must be nil for Command.
	// Native negotiation requires a named server or an injected credential store.
	// Use Authorization for MCP resource discovery, never generic service.OAuth.
	Auth service.Auth

	// Command selects stdio. Use an absolute executable or a trusted PATH name.
	// Args are passed directly. Cwd must be absolute when set. Env maps child
	// variable names to explicit service.Environment sources read at child startup.
	Command string
	Args    []string
	Env     map[string]service.Source
	Cwd     string

	// Timeout bounds each HTTP exchange, including SSE. Zero selects five minutes.
	Timeout time.Duration
	// MaxRequestBytes bounds buffered uploads. Zero selects 1 MiB.
	MaxRequestBytes int64
	// MaxConcurrentRequests includes streams. Zero selects 64; maximum 1024; excess gets 503.
	MaxConcurrentRequests int
	// MaxSessions bounds session mappings across all clients. Zero selects 1024 for HTTP and 16 for stdio.
	MaxSessions int
	// SessionTTL bounds mapping lifetime from creation, not idle time. Zero
	// selects 30 minutes. Expired mappings return 404; clients must initialize again.
	SessionTTL time.Duration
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
	return upstream.EndpointClient(c.url, c.token)
}
