package gateway

import (
	"net/http"
	"time"
)

type Config struct {
	BaseURL         string
	Auth            func(*http.Request) error
	Timeout         time.Duration
	MaxRequestBytes int64
}
