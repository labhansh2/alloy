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
	Timeout         time.Duration
	MaxRequestBytes int64
}
