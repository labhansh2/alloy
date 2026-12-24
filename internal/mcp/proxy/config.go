package proxy

import (
	"net/http"
	"time"

	"alloy/internal/mcp/stdio"
)

// Config contains only forwarding settings. Public registration, credential
// checks, and interactive login are owned by the SDK composition boundary.
type Config struct {
	Command               *stdio.Command
	URL                   string
	Auth                  func(*http.Request) error
	ObserveResponse       func(*http.Response) error
	Timeout               time.Duration
	MaxRequestBytes       int64
	MaxConcurrentRequests int
	MaxSessions           int
	SessionTTL            time.Duration
}
