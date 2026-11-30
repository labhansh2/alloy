package proxy

import (
	"net/http"
	"time"
)

// Config contains only forwarding settings, not SDK registration/login hooks.
type Config struct {
	BaseURL         string
	Auth            func(*http.Request) error
	Timeout         time.Duration
	MaxRequestBytes int64
}
