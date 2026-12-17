package http_test

import (
	"net/http"
	"net/http/httptest"
	"net/url"
	"testing"

	upstream "alloy/internal/http"
)

func TestAuthenticationDestinationGuard(t *testing.T) {
	for name, mutate := range map[string]func(*http.Request){
		"scheme":        func(r *http.Request) { r.URL.Scheme = "http" },
		"host":          func(r *http.Request) { r.URL.Host = "outside.example" },
		"path":          func(r *http.Request) { r.URL.Path = "/other" },
		"raw path":      func(r *http.Request) { r.URL.RawPath = "/%64ata" },
		"opaque":        func(r *http.Request) { r.URL.Opaque = "//outside.example/data" },
		"userinfo":      func(r *http.Request) { r.URL.User = url.User("unexpected") },
		"host override": func(r *http.Request) { r.Host = "outside.example" },
		"nil URL":       func(r *http.Request) { r.URL = nil },
	} {
		t.Run(name, func(t *testing.T) {
			r := httptest.NewRequest("GET", "https://approved.example/data", nil)
			before := *r.URL
			mutate(r)

			if upstream.SameDestination(r, before) {
				t.Fatal("authentication changed the fixed destination")
			}
		})
	}

	r := httptest.NewRequest("GET", "https://approved.example/data", nil)
	before := *r.URL

	r.URL.RawQuery = "signature=server-signature"
	if !upstream.SameDestination(r, before) {
		t.Fatal("query signing changed the destination")
	}
}
