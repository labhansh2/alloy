// Package gateway serves an authorized, fixed-upstream HTTP connection.
// Authentication and grants are checked by the server before invoking it.
package gateway

import (
	"bytes"
	"context"
	"errors"
	"io"
	"log"
	"net"
	"net/http"
	"net/http/httputil"
	"net/url"
	"time"

	upstream "alloy/internal/http"
)

type Gateway struct {
	proxy     *httputil.ReverseProxy
	transport *http.Transport
	timeout   time.Duration
	maxBytes  int64
}

func New(config Config) (*Gateway, error) {
	u, err := url.Parse(config.BaseURL)
	if err != nil || u.Hostname() == "" || u.User != nil || u.RawQuery != "" || u.ForceQuery || u.Fragment != "" {
		return nil, errors.New("invalid upstream HTTP base URL")
	}

	ip := net.ParseIP(u.Hostname())
	if u.Scheme != "https" && !(u.Scheme == "http" && ip != nil && ip.IsLoopback()) {
		return nil, errors.New("upstream HTTP requires HTTPS or explicit loopback HTTP")
	}

	if !upstream.SafePath(u.Path) || config.Auth == nil || config.Timeout < 0 || config.MaxRequestBytes < 0 {
		return nil, errors.New("invalid HTTP path, authentication, or limits")
	}

	if config.Timeout == 0 {
		config.Timeout = time.Minute
	}

	if config.MaxRequestBytes == 0 {
		config.MaxRequestBytes = 1 << 20
	}

	transport := upstream.Transport(config.Timeout)

	policy, err := upstream.CompilePolicy(config.Request, "")
	if err != nil {
		return nil, err
	}

	proxy := &httputil.ReverseProxy{
		Rewrite: func(r *httputil.ProxyRequest) {
			r.Out.URL.Path = "/" + r.In.PathValue("path")
			r.Out.URL.RawPath = ""
			r.SetURL(u)

			// Remove Alloy authority, ambient cookies, forwarding identity, and
			// common auth headers before the server authenticator runs. Native
			// service-specific policy belongs in the registered authenticator.
			upstream.StripCallerAuthority(r.Out.Header)
		},
		Transport:     authenticatedTransport{base: transport, auth: config.Auth, policy: policy},
		FlushInterval: -1,
		ErrorLog:      log.New(io.Discard, "", 0),
		ErrorHandler: func(w http.ResponseWriter, _ *http.Request, _ error) {
			// Authenticator/transport errors may contain secrets. Do not echo them.
			http.Error(w, "upstream HTTP request failed", http.StatusBadGateway)
		},
		ModifyResponse: func(response *http.Response) error {
			if config.ObserveResponse != nil {
				config.ObserveResponse(response)
			}

			switch response.StatusCode {
			case http.StatusMultipleChoices, http.StatusMovedPermanently, http.StatusFound,
				http.StatusSeeOther, http.StatusUseProxy,
				http.StatusTemporaryRedirect, http.StatusPermanentRedirect:
				return errors.New("upstream HTTP redirects are not supported")
			}

			response.Header.Del("Set-Cookie")
			response.Header.Del("WWW-Authenticate")

			return nil
		},
	}

	return &Gateway{proxy: proxy, transport: transport, timeout: config.Timeout, maxBytes: config.MaxRequestBytes}, nil
}

func (g *Gateway) Close() {
	g.transport.CloseIdleConnections()
}

func (g *Gateway) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if r.Method == http.MethodConnect || r.Header.Get("Upgrade") != "" || !upstream.SafePath(r.PathValue("path")) {
		http.Error(w, "unsupported HTTP request", http.StatusBadRequest)
		return
	}

	ctx, cancel := context.WithTimeout(r.Context(), g.timeout)
	defer cancel()

	deadline := time.Now().Add(g.timeout)
	_ = http.NewResponseController(w).SetReadDeadline(deadline)
	_ = http.NewResponseController(w).SetWriteDeadline(deadline)

	body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, g.maxBytes))
	if err != nil {
		http.Error(w, "HTTP request body is invalid or too large", http.StatusRequestEntityTooLarge)
		return
	}

	r = r.Clone(ctx)
	r.Body = io.NopCloser(bytes.NewReader(body))
	r.ContentLength = int64(len(body))
	// Permit streaming up to the explicit request deadline, rather than the
	// server's shorter default write timeout. Client cancellation still applies.
	g.proxy.ServeHTTP(w, r)
}

type authenticatedTransport struct {
	base   http.RoundTripper
	auth   func(*http.Request) error
	policy upstream.RequestPolicy
}

func (t authenticatedTransport) RoundTrip(r *http.Request) (*http.Response, error) {
	before := *r.URL
	if err := t.policy.Apply(r); err != nil {
		return nil, err
	}

	if err := t.auth(r); err != nil {
		return nil, errors.New("upstream authentication unavailable")
	}

	if r.URL == nil || r.URL.Scheme != before.Scheme || r.URL.Host != before.Host || r.URL.Path != before.Path || r.URL.RawPath != before.RawPath || r.URL.Opaque != "" || r.URL.User != nil || (r.Host != "" && r.Host != r.URL.Host) {
		return nil, errors.New("authentication changed upstream destination")
	}

	return t.base.RoundTrip(r)
}
