package service

import (
	"net/http"

	upstream "alloy/internal/http"
)

// Connection contains Alloy settings, never upstream credentials. Obtain it
// through node.HTTP. Possession retains the client's existing Alloy grants.
type Connection struct{ baseURL, token string }

func NewConnection(baseURL, token string) Connection { return Connection{baseURL, token} }
func (c Connection) BaseURL() string                 { return c.baseURL }
func (c Connection) HTTPClient() *http.Client        { return upstream.GatewayClient(c.baseURL, c.token) }
func (c Connection) String() string                  { return "service.Connection{credentials:redacted}" }
func (c Connection) GoString() string                { return c.String() }
