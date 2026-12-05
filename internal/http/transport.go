package http

import (
	"errors"
	"net"
	"net/http"
	"net/url"
	"slices"
	"time"
)

// Transport constructs an owned transport. Ambient proxy settings are deliberately
// disabled. A zero header timeout supports long-lived streaming responses.
func Transport(headerTimeout time.Duration) *http.Transport {
	return &http.Transport{
		DialContext:            (&net.Dialer{Timeout: 10 * time.Second}).DialContext,
		TLSHandshakeTimeout:    10 * time.Second,
		ResponseHeaderTimeout:  headerTimeout,
		IdleConnTimeout:        30 * time.Second,
		MaxResponseHeaderBytes: 64 << 10,
		DisableCompression:     true,
	}
}

func RejectRedirect(*http.Request, []*http.Request) error {
	return errors.New("outbound redirects are not supported")
}

// URL accepts an operator-approved HTTPS endpoint or literal loopback HTTP.
// Discovery and resource-specific path validation remain integration policy.
func URL(value string) (*url.URL, error) {
	u, err := url.Parse(value)
	if err != nil || u.Hostname() == "" || u.User != nil || u.RawQuery != "" || u.ForceQuery || u.Fragment != "" || u.Opaque != "" {
		return nil, errors.New("invalid outbound endpoint")
	}

	ip := net.ParseIP(u.Hostname())
	if u.Scheme != "https" && !(u.Scheme == "http" && ip != nil && ip.IsLoopback()) {
		return nil, errors.New("outbound endpoints require HTTPS or literal loopback HTTP")
	}

	return u, nil
}

func Origin(u *url.URL) string { return u.Scheme + "://" + u.Host }

// Origins prevents transport to unapproved destinations, including URLs supplied
// by discovery. The allowlist is copied; userinfo and overridden Host are rejected.
func Origins(base http.RoundTripper, origins ...string) http.RoundTripper {
	return &originTransport{base: base, origins: slices.Clone(origins)}
}

type originTransport struct {
	base    http.RoundTripper
	origins []string
}

func (t *originTransport) RoundTrip(r *http.Request) (*http.Response, error) {
	if r.URL == nil || r.URL.User != nil || !slices.Contains(t.origins, Origin(r.URL)) || (r.Host != "" && r.Host != r.URL.Host) {
		return nil, errors.New("outbound request outside approved origins")
	}

	return t.base.RoundTrip(r)
}

func (t *originTransport) CloseIdleConnections() {
	if closer, ok := t.base.(interface{ CloseIdleConnections() }); ok {
		closer.CloseIdleConnections()
	}
}
