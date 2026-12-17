package proxy

import (
	upstream "alloy/internal/http"
	"net/http"
	"time"
)

// Config contains only forwarding settings, not SDK registration/login hooks.
type Config struct {
	BaseURL         string
	Auth            func(*http.Request) error
	Request         upstream.RequestPolicy
	ObserveResponse func(*http.Response)
	Timeout         time.Duration
	MaxRequestBytes int64
}
