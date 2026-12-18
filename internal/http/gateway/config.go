package gateway

import (
	"context"
	"net/http"
	"time"

	upstream "alloy/internal/http"
)

type Config struct {
	BaseURL         string
	Auth            func(*http.Request) error
	Request         upstream.RequestPolicy
	ObserveResponse func(ctx context.Context, method string, status int)
	Timeout         time.Duration
	MaxRequestBytes int64
}

// ExactConfig binds a protocol with a strict header allowlist to one URL.
type ExactConfig struct {
	Protocol              string
	URL                   string
	Auth                  func(*http.Request) error
	ProtectedHeader       func(string) bool
	ObserveResponse       func(*http.Response) error
	Timeout               time.Duration
	MaxRequestBytes       int64
	MaxConcurrentRequests int
}
