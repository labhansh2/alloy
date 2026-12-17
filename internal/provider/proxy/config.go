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
	Timeout         time.Duration
	MaxRequestBytes int64
}
