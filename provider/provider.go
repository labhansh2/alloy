// Package provider describes native HTTP service connections. Alloy manages
// access and upstream authentication without translating inference APIs.
package provider

import (
	"context"
	"errors"
	"net/http"
	"time"

	upstream "alloy/internal/http"
	"alloy/service"
)

// Authenticator applies upstream authentication to a server-owned request.
// Implementations are trusted server code and must be safe for concurrent use.
// They may use request.Context() for supported token refresh or cancellation.
type Authenticator func(request *http.Request) error

// Config registers an operator-approved upstream, not an Alloy model catalog.
// HTTPS is required except for explicitly configured loopback HTTP services.
type Config struct {
	BaseURL string
	// Authentication is the declarative alternative to legacy callbacks. Do not
	// combine it with Auth, CheckAuth, or Login. Missing login never blocks Run.
	Authentication service.Auth
	// AuthPolicy supplies adapter-supported methods and defaults.
	AuthPolicy service.Policy
	// PrepareRequest applies vendor query/header policy before shared auth.
	// It is trusted adapter code, not part of a serializable declaration.
	PrepareRequest func(*http.Request)
	Auth           Authenticator
	// CheckAuth validates managed credentials before the server opens a listener.
	// Nil leaves credential validation to the explicit authenticator.
	CheckAuth func(context.Context) error
	// Login performs explicit provider setup. It is never called by normal Run.
	Login func(context.Context, LoginOptions) error
	// Timeout bounds an entire upstream request, including streamed output.
	// Zero selects one minute.
	Timeout time.Duration
	// MaxRequestBytes bounds buffered request bodies. Zero selects 1 MiB.
	MaxRequestBytes int64
}

// FromHTTP keeps native HTTP behavior while registering provider permissions.
func FromHTTP(config service.HTTP) Config {
	return Config{BaseURL: config.BaseURL, Authentication: config.Auth, Timeout: config.Timeout, MaxRequestBytes: config.MaxRequestBytes}
}

// LoginOptions selects an explicit provider login method. Providers document
// their supported methods; a zero value selects their browser flow.
type LoginOptions struct {
	Method string
}

// HTTPClient supplies a native client with no environment proxy, no redirects,
// and a one-minute request timeout. It contains no provider or Alloy secrets.
func (c Connection) HTTPClient() *http.Client {
	return upstream.Client(time.Minute)
}

// BearerToken creates server-side bearer authentication, for example an API key.
// It does not implement browser login or imply subscription-backed API access.
func BearerToken(token string) (Authenticator, error) {
	auth, err := upstream.BearerToken(token)
	switch err {
	case upstream.ErrEmptyCredential:
		return nil, errors.New("provider bearer token must be nonempty and contain no whitespace")
	case upstream.ErrInvalidCredential:
		return nil, errors.New("invalid provider bearer token")
	default:
		return auth, err
	}
}

// Connection contains native client settings for an authorized Alloy gateway.
// Its token is an Alloy credential, never the upstream provider credential.
// Treat it as sensitive; Token deliberately exposes authority for native SDKs.
type Connection struct {
	baseURL string
	token   string
}

// NewConnection packages native settings. It does not validate access; normal
// callers should obtain a connection through node.Provider instead.
func NewConnection(baseURL, token string) Connection {
	return Connection{baseURL: baseURL, token: token}
}

func (c Connection) BaseURL() string {
	return c.baseURL
}

func (c Connection) Token() string {
	return c.token
}

func (c Connection) String() string {
	return "provider.Connection{credentials:redacted}"
}

func (c Connection) GoString() string {
	return c.String()
}
