package http

import (
	"errors"
	"net/http"
	"net/url"
	"strings"
)

// GatewayClient attaches Alloy authority only below one gateway path. It does
// not inherit proxies, cookies, redirects, or a stream-cutting client timeout.
func GatewayClient(baseURL, token string) *http.Client {
	base, err := url.Parse(baseURL)
	client := Client(0)
	client.Transport = gatewayTransport{base: base, invalid: err != nil, token: token}

	return client
}

type gatewayTransport struct {
	base    *url.URL
	invalid bool
	token   string
}

func (t gatewayTransport) RoundTrip(r *http.Request) (*http.Response, error) {
	if t.invalid || t.base == nil || t.base.Host == "" || t.base.User != nil || t.base.RawQuery != "" || t.base.Fragment != "" ||
		r.URL == nil || r.URL.User != nil || Origin(r.URL) != Origin(t.base) ||
		(r.Host != "" && r.Host != r.URL.Host) || !strings.HasSuffix(t.base.Path, "/") ||
		!strings.HasPrefix(r.URL.Path, t.base.Path) || !SafePath(r.URL.Path) || r.URL.RawPath != "" {
		if r.Body != nil {
			_ = r.Body.Close()
		}

		return nil, errors.New("HTTP client may only contact its configured Alloy gateway")
	}

	r = r.Clone(r.Context())
	StripCallerAuthority(r.Header)
	r.Header.Set("Authorization", "Bearer "+t.token)

	return nativeTransport.RoundTrip(r)
}

func (gatewayTransport) CloseIdleConnections() { nativeTransport.CloseIdleConnections() }

// SafePath rejects ambiguous paths before joining a fixed upstream base path.
func SafePath(path string) bool {
	if strings.ContainsAny(path, "%\\") {
		return false
	}

	for _, part := range strings.Split(path, "/") {
		if part == "." || part == ".." {
			return false
		}
	}

	return true
}
