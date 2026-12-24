// Package gateway serves an authorized, fixed-upstream HTTP connection.
// Authentication and grants are checked by the server before invoking it.
package gateway

import (
	"bytes"
	"context"
	"errors"
	"io"
	"log"
	"maps"
	"net/http"
	"net/http/httputil"
	"net/url"
	"slices"
	"time"

	upstream "alloy/internal/http"
)

type Gateway struct{ *engine }

// Exact serves one registered URL with protocol-owned session metadata.
type Exact struct{ *engine }

// Admission reserves protocol state for a bounded incoming exchange.
type Admission interface {
	Admit() (status int, message string)
	Release()
}

// Session is scoped to one authorized exchange. Admit runs after request
// capacity is acquired and before reading the body. A nonzero status rejects
// admission. Release runs on every exit following successful admission.
type Session interface {
	Admission
	RequestHeaders() http.Header
	FilterResponse(*http.Response) error
}

var discardLog = log.New(io.Discard, "", 0)

type engine struct {
	*Limits
	target    *url.URL
	transport *http.Transport
	outbound  upstream.ResponseTransport
	observe   func(*http.Response) error
	failure   string
}

// Limits applies the same upload, concurrency and deadline policy to network
// forwarding and local protocol handlers.
type Limits struct {
	timeout  time.Duration
	maxBytes int64
	slots    chan struct{}
	protocol string
}

func New(config Config) (*Gateway, error) {
	policy, err := upstream.CompilePolicy(config.Request, "")
	if err != nil {
		return nil, err
	}

	if config.MaxConcurrentRequests == 0 {
		config.MaxConcurrentRequests = DefaultConcurrentRequests
	}

	g, err := newEngine(config.BaseURL, config.Timeout, config.MaxRequestBytes, config.MaxConcurrentRequests,
		authenticatedTransport{auth: config.Auth, policy: policy})
	if err != nil {
		return nil, err
	}

	g.failure = "upstream HTTP request failed"
	if config.ObserveResponse != nil {
		g.observe = func(response *http.Response) error {
			config.ObserveResponse(response.Request.Context(), response.Request.Method, response.StatusCode)
			return nil
		}
	}

	return &Gateway{g}, nil
}

func NewExact(config ExactConfig) (*Exact, error) {
	if config.ProtectedHeader == nil {
		return nil, errors.New("invalid exact endpoint policy")
	}

	g, err := newEngine(config.URL, config.Timeout, config.MaxRequestBytes, config.MaxConcurrentRequests,
		authenticatedTransport{auth: config.Auth, protected: config.ProtectedHeader})
	if err != nil {
		return nil, err
	}

	g.protocol = config.Protocol
	g.failure = config.Protocol + " upstream request failed"
	g.observe = config.ObserveResponse

	return &Exact{g}, nil
}

func newEngine(base string, timeout time.Duration, maxBytes int64, capacity int, auth authenticatedTransport) (*engine, error) {
	u, err := upstream.URL(base)
	if err != nil {
		return nil, err
	}

	if !upstream.SafePath(u.Path) || auth.auth == nil {
		return nil, errors.New("invalid HTTP path, authentication, or limits")
	}

	limits, err := NewLimits("HTTP", timeout, maxBytes, capacity)
	if err != nil {
		return nil, err
	}

	transport := upstream.Transport(limits.timeout)
	auth.base = transport

	return &engine{
		Limits:    limits,
		target:    u,
		transport: transport,
		outbound:  upstream.ResponseTransport{Base: auth, ForwardTrailers: auth.protected == nil},
	}, nil
}

func NewLimits(protocol string, timeout time.Duration, maxBytes int64, capacity int) (*Limits, error) {
	if timeout < 0 || maxBytes < 0 {
		return nil, errors.New("invalid HTTP limits")
	}

	if capacity < 1 || capacity > MaxConcurrentRequests {
		return nil, errors.New("invalid concurrent request limit")
	}

	if timeout == 0 {
		timeout = time.Minute
	}

	if maxBytes == 0 {
		maxBytes = 1 << 20
	}

	return &Limits{protocol: protocol, timeout: timeout, maxBytes: maxBytes, slots: make(chan struct{}, capacity)}, nil
}

func (g *engine) Close() { g.transport.CloseIdleConnections() }

func (g *Gateway) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if r.Method == http.MethodConnect || r.Header.Get("Upgrade") != "" || !upstream.SafePath(r.PathValue("path")) {
		http.Error(w, "unsupported HTTP request", http.StatusBadRequest)
		return
	}

	g.serve(w, r, nil, func(w http.ResponseWriter, r *http.Request) { g.forward(w, r, nil) })
}

func (g *Exact) Serve(w http.ResponseWriter, r *http.Request, session Session) {
	g.Limits.ServeExact(w, r, session, func(w http.ResponseWriter, r *http.Request) { g.forward(w, r, session) })
}

// ServeExact validates a fixed route before admitting the request and reading its body.
func (g *Limits) ServeExact(w http.ResponseWriter, r *http.Request, session Admission, next http.HandlerFunc) {
	if session == nil || r.Method == http.MethodConnect || r.Header.Get("Upgrade") != "" || r.URL.RawQuery != "" || r.URL.ForceQuery {
		http.Error(w, "unsupported "+g.protocol+" transport request", http.StatusBadRequest)
		return
	}

	g.serve(w, r, session, next)
}

func (g *Limits) serve(w http.ResponseWriter, r *http.Request, session Admission, next http.HandlerFunc) {
	select {
	case g.slots <- struct{}{}:
		defer func() { <-g.slots }()
	default:
		// Avoid net/http draining a stalled HTTP/1 upload before sending 503.
		if r.ProtoMajor == 1 && r.ContentLength != 0 {
			w.Header().Set("Connection", "close")
		}

		http.Error(w, g.protocol+" connection busy", http.StatusServiceUnavailable)

		return
	}

	if session != nil {
		if status, message := session.Admit(); status != 0 {
			http.Error(w, message, status)
			return
		}
		defer session.Release()
	}

	ctx, cancel := context.WithTimeout(r.Context(), g.timeout)
	defer cancel()

	// Override the server write timeout so streams can use the full exchange deadline.
	deadline, _ := ctx.Deadline()
	_ = http.NewResponseController(w).SetReadDeadline(deadline)
	_ = http.NewResponseController(w).SetWriteDeadline(deadline)

	body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, g.maxBytes))
	if err != nil {
		http.Error(w, g.protocol+" request body is invalid or too large", http.StatusRequestEntityTooLarge)
		return
	}

	r = r.Clone(ctx)
	r.GetBody = func() (io.ReadCloser, error) {
		return io.NopCloser(bytes.NewReader(body)), nil
	}
	r.Body, _ = r.GetBody()
	r.Trailer = nil
	r.TransferEncoding = nil
	r.ContentLength = int64(len(body))

	next(w, r)
}

func (g *engine) forward(w http.ResponseWriter, r *http.Request, session Session) {
	proxy := httputil.ReverseProxy{
		Rewrite: func(p *httputil.ProxyRequest) {
			if session != nil {
				u := *g.target
				p.Out.URL = &u
				p.Out.Host = u.Host
				p.Out.Header = session.RequestHeaders()

				return
			}

			p.Out.URL.Path = "/" + p.In.PathValue("path")
			p.Out.URL.RawPath = ""
			p.SetURL(g.target)
		},
		Transport:     g.outbound,
		FlushInterval: -1,
		ErrorLog:      discardLog,
		ErrorHandler: func(w http.ResponseWriter, _ *http.Request, _ error) {
			// Authentication and transport errors can contain credentials.
			http.Error(w, g.failure, http.StatusBadGateway)
		},
		ModifyResponse: func(response *http.Response) error {
			if g.observe != nil {
				if err := g.observe(response); err != nil {
					return err
				}
			}

			if err := upstream.ValidateResponseStatus(response.StatusCode); err != nil {
				return err
			}

			upstream.StripResponseCredentials(response.Header)

			if session != nil {
				return session.FilterResponse(response)
			}

			return nil
		},
	}
	proxy.ServeHTTP(w, r)
}

type authenticatedTransport struct {
	base      http.RoundTripper
	protected func(string) bool
	auth      func(*http.Request) error
	policy    upstream.RequestPolicy
}

func (t authenticatedTransport) RoundTrip(r *http.Request) (*http.Response, error) {
	if t.protected != nil {
		if err := t.authenticateExact(r); err != nil {
			return nil, err
		}
	} else if err := upstream.PrepareRequest(r, t.policy, t.auth); err != nil {
		return nil, upstream.ErrUnavailable
	}

	return t.base.RoundTrip(r)
}

// Exact endpoints also forbid signed queries and changes to protocol metadata.
func (t authenticatedTransport) authenticateExact(r *http.Request) error {
	endpoint, host := *r.URL, r.Host
	protected := t.protocolHeaders(r.Header).Clone()

	if err := upstream.PrepareRequest(r, t.policy, t.auth); err != nil {
		return upstream.ErrUnavailable
	}

	if r.URL == nil || *r.URL != endpoint || r.Host != host {
		return upstream.ErrUnavailable
	}

	if !maps.EqualFunc(protected, t.protocolHeaders(r.Header), slices.Equal) {
		return upstream.ErrUnavailable
	}

	for name := range r.Header {
		if !t.protected(name) && upstream.ValidateCredentialHeader(name) != nil {
			return upstream.ErrUnavailable
		}
	}

	return nil
}

func (t authenticatedTransport) protocolHeaders(header http.Header) http.Header {
	protected := make(http.Header)

	for name, values := range header {
		if t.protected(name) {
			// Compare raw map keys so alternate casing cannot insert a
			// duplicate or hide a change from canonical Header accessors.
			protected[name] = values
		}
	}

	return protected
}
