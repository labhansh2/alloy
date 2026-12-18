package gateway

import (
	upstream "alloy/internal/http"
	"net/http"
	"time"
)

type Config struct {
	BaseURL         string
	Auth            func(*http.Request) error
	Request         upstream.RequestPolicy
	ObserveResponse func(*http.Response)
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
