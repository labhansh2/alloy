// Package gateway serves an authorized, fixed-upstream HTTP connection.
// Authentication and grants are checked by the server before invoking it.
package gateway

import (
	"bytes"
	"context"
	"errors"
	"io"
	"log"
	"net/http"
	"net/http/httputil"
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
	u, err := upstream.URL(config.BaseURL)
	if err != nil {
		return nil, err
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
		},
		Transport: upstream.ResponseTransport{
			Base:            authenticatedTransport{base: transport, auth: config.Auth, policy: policy},
			ForwardTrailers: true,
		},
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

			if err := upstream.ValidateResponseStatus(response.StatusCode); err != nil {
				return err
			}

			upstream.StripResponseCredentials(response.Header)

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
	if err := upstream.PrepareRequest(r, t.policy, t.auth); err != nil {
		return nil, upstream.ErrUnavailable
	}

	return t.base.RoundTrip(r)
}
