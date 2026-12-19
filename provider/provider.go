// Package provider describes native HTTP service connections. Alloy manages
// access and upstream authentication without translating inference APIs.
package provider

import (
	"errors"
	"net/http"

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
	service.HTTP
	// AuthPolicy supplies adapter-supported methods and defaults.
	AuthPolicy service.Policy
	// RequiredRequest is non-disableable preset sanitization, merged with Request.
	RequiredRequest service.RequestPolicy
}

// HTTPClient attaches Alloy authority only to the configured gateway. It
// rejects redirects, ignores environment proxies and has no total timeout.
// Use the request context to cancel a call or stream.
func (c Connection) HTTPClient() *http.Client {
	return upstream.ProviderGatewayClient(c.baseURL, c.token)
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
// Treat it as sensitive; Token exposes authority for trusted custom integrations.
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
