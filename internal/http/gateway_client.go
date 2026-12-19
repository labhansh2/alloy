package http

import (
	"errors"
	"net/http"
	"net/url"
	"strings"
)

// GatewayClient attaches Alloy authority only below one ordinary HTTP gateway.
func GatewayClient(baseURL, token string) *http.Client {
	return gatewayClient(baseURL, token, false)
}

// ProviderGatewayClient permits native SDK path escaping below the fixed
// gateway prefix. Both clients reject redirects and leave stream duration to
// the request context and server.
func ProviderGatewayClient(baseURL, token string) *http.Client {
	return gatewayClient(baseURL, token, true)
}

func gatewayClient(baseURL, token string, allowEscapedPath bool) *http.Client {
	client := Client(0)

	base, err := url.Parse(baseURL)
	if err != nil || (base.Scheme != "http" && base.Scheme != "https") || base.Hostname() == "" ||
		base.User != nil || base.Opaque != "" || base.RawQuery != "" || base.ForceQuery ||
		base.Fragment != "" || base.RawPath != "" || !strings.HasSuffix(base.Path, "/") || !SafePath(base.Path) {
		base = nil
	}

	client.Transport = gatewayTransport{base: base, token: token, allowEscapedPath: allowEscapedPath}

	return client
}

type gatewayTransport struct {
	base             *url.URL
	token            string
	allowEscapedPath bool
}

func (t gatewayTransport) RoundTrip(r *http.Request) (*http.Response, error) {
	u := r.URL
	if t.base == nil || u == nil || u.Opaque != "" || u.User != nil || Origin(u) != Origin(t.base) ||
		(r.Host != "" && r.Host != u.Host) || !t.allowedPath(u) {
		if r.Body != nil {
			_ = r.Body.Close()
		}

		return nil, errors.New("HTTP client may only contact its configured Alloy gateway")
	}

	out := r.Clone(r.Context())
	StripCallerAuthority(out.Header)

	// Only the validated Request.Host (or URL.Host) may select the wire host.
	for name := range out.Header {
		if strings.EqualFold(name, "Host") {
			delete(out.Header, name)
		}
	}

	out.Header.Set("Authorization", "Bearer "+t.token)

	response, err := nativeTransport.RoundTrip(out)
	if response != nil {
		// Keep the authenticated wire request out of SDK response diagnostics.
		response.Request = r
	}

	return response, err
}

func (t gatewayTransport) allowedPath(u *url.URL) bool {
	if !strings.HasPrefix(u.Path, t.base.Path) || !SafePath(u.Path) {
		return false
	}

	if u.RawPath == "" {
		return true
	}

	// The router matches the escaped prefix. Require that prefix on the
	// wire as well as in the decoded path, and reject inconsistent RawPath.
	escaped := u.EscapedPath()

	return t.allowEscapedPath && u.RawPath == escaped && strings.HasPrefix(escaped, t.base.EscapedPath())
}

func (gatewayTransport) CloseIdleConnections() { nativeTransport.CloseIdleConnections() }

func (gatewayTransport) String() string { return "gatewayTransport{credentials:redacted}" }

func (t gatewayTransport) GoString() string { return t.String() }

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
