package http

import (
	"errors"
	"net"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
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

// Client shares the process-wide secret-free transport while keeping timeout and
// redirect policy local to each client. No client-wide timeout means the caller
// owns request cancellation and streaming duration.
func Client(timeout time.Duration) *http.Client {
	return &http.Client{Transport: nativeTransport, Timeout: timeout, CheckRedirect: RejectRedirect}
}

var nativeTransport = Transport(0)

// EndpointClient adds an Alloy credential only for one exact endpoint. It is
// deliberately separate from upstream gateway authentication: it does not strip
// native service headers, own credential persistence, or grant resource access.
func EndpointClient(endpoint, token string) *http.Client {
	client := Client(0)
	client.Transport = endpointTransport{endpoint: endpoint, token: token}

	return client
}

type endpointTransport struct{ endpoint, token string }

func (t endpointTransport) RoundTrip(r *http.Request) (*http.Response, error) {
	if r.URL.String() != t.endpoint || (r.Host != "" && r.Host != r.URL.Host) {
		if r.Body != nil {
			_ = r.Body.Close()
		}

		return nil, errors.New("client may only contact its configured Alloy endpoint")
	}

	r = r.Clone(r.Context())
	r.Header.Set("Authorization", "Bearer "+t.token)

	return nativeTransport.RoundTrip(r)
}

func (endpointTransport) CloseIdleConnections() { nativeTransport.CloseIdleConnections() }

// URL accepts an operator-approved HTTPS endpoint or literal loopback HTTP.
// An explicit port must be 1-65535; absent ports are valid and an empty port
// suffix is rejected. Discovery and resource-specific path validation remain
// integration policy.
func URL(value string) (*url.URL, error) {
	u, err := url.Parse(value)
	if err != nil || u.Hostname() == "" || u.User != nil || u.RawQuery != "" || u.ForceQuery || u.Fragment != "" || u.Opaque != "" || !validOutboundPort(u) {
		return nil, errors.New("invalid outbound endpoint")
	}

	ip := net.ParseIP(u.Hostname())
	if u.Scheme != "https" && !(u.Scheme == "http" && ip != nil && ip.IsLoopback()) {
		return nil, errors.New("outbound endpoints require HTTPS or literal loopback HTTP")
	}

	return u, nil
}

func validOutboundPort(u *url.URL) bool {
	if strings.HasSuffix(u.Host, ":") {
		return false
	}

	port := u.Port()
	if port == "" {
		return true
	}

	value, err := strconv.Atoi(port)

	return err == nil && value > 0 && value <= 65535
}

func Origin(u *url.URL) string { return u.Scheme + "://" + u.Host }

// SameDestination checks the fixed destination after trusted authentication.
// Drivers may add query credentials/signatures, but cannot redirect authority
// to another origin or path. MCP retains its stricter exact-resource check.
func SameDestination(r *http.Request, before url.URL) bool {
	return r != nil && r.URL != nil && r.URL.Scheme == before.Scheme && r.URL.Host == before.Host &&
		r.URL.Path == before.Path && r.URL.RawPath == before.RawPath && r.URL.Opaque == "" && r.URL.User == nil &&
		(r.Host == "" || r.Host == r.URL.Host)
}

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
