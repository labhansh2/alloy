// Package proxy forwards native Streamable HTTP exchanges without decoding
// MCP messages. The server must authorize each exchange before invoking it.
package proxy

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"io"
	"log"
	"net"
	"net/http"
	"net/http/httputil"
	"net/url"
	"strings"
	"sync"
	"time"

	upstream "alloy/internal/http"
)

const sessionHeader = "Mcp-Session-Id"

type session struct {
	owner    string
	upstream string
	expires  time.Time
}

type Gateway struct {
	mu        sync.Mutex
	sessions  map[string]session
	pending   int
	config    Config
	url       *url.URL
	transport *http.Transport
	slots     chan struct{}
}

func New(config Config) (*Gateway, error) {
	u, err := url.Parse(config.URL)
	if err != nil || u.Hostname() == "" || u.User != nil || u.RawQuery != "" || u.ForceQuery || u.Fragment != "" || u.Opaque != "" {
		return nil, errors.New("invalid MCP endpoint URL")
	}

	ip := net.ParseIP(u.Hostname())
	if u.Scheme != "https" && !(u.Scheme == "http" && ip != nil && ip.IsLoopback()) {
		return nil, errors.New("MCP requires HTTPS or explicit loopback HTTP")
	}

	if strings.ContainsAny(u.Path, "%\\") || config.Auth == nil || config.Timeout < 0 || config.MaxRequestBytes < 0 || config.MaxConcurrentRequests < 0 || config.MaxSessions < 0 || config.SessionTTL < 0 {
		return nil, errors.New("invalid MCP authentication, path, or limits")
	}

	for _, part := range strings.Split(u.Path, "/") {
		if part == "." || part == ".." {
			return nil, errors.New("invalid MCP endpoint path")
		}
	}

	if config.Timeout == 0 {
		config.Timeout = 5 * time.Minute
	}

	if config.MaxRequestBytes == 0 {
		config.MaxRequestBytes = 1 << 20
	}

	if config.MaxConcurrentRequests == 0 {
		config.MaxConcurrentRequests = 64
	}

	if config.MaxSessions == 0 {
		config.MaxSessions = 1024
	}

	if config.SessionTTL == 0 {
		config.SessionTTL = 30 * time.Minute
	}

	return &Gateway{
		config:    config,
		url:       u,
		sessions:  make(map[string]session),
		slots:     make(chan struct{}, config.MaxConcurrentRequests),
		transport: upstream.Transport(config.Timeout),
	}, nil
}

func (g *Gateway) Close() {
	g.transport.CloseIdleConnections()
	g.mu.Lock()
	clear(g.sessions)
	g.mu.Unlock()
}

// ServeHTTP binds session routing to the authenticated client, never its node name.
func (g *Gateway) ServeHTTP(w http.ResponseWriter, r *http.Request, owner string) {
	if (r.Method != http.MethodPost && r.Method != http.MethodGet && r.Method != http.MethodDelete) || r.Header.Get("Upgrade") != "" || r.URL.RawQuery != "" || r.URL.ForceQuery {
		http.Error(w, "unsupported MCP transport request", http.StatusBadRequest)
		return
	}

	select {
	case g.slots <- struct{}{}:
		defer func() { <-g.slots }()
	default:
		http.Error(w, "MCP connection busy", http.StatusServiceUnavailable)
		return
	}

	ids := r.Header.Values(sessionHeader)
	if len(ids) > 1 || (len(ids) == 1 && !validSessionID(ids[0])) {
		http.Error(w, "invalid MCP session", http.StatusBadRequest)
		return
	}

	id := r.Header.Get(sessionHeader)

	upstreamID, status := g.admit(id, owner)
	if status != 0 {
		http.Error(w, "MCP session unavailable", status)
		return
	}

	if id == "" {
		defer func() { g.mu.Lock(); g.pending--; g.mu.Unlock() }()
	}

	ctx, cancel := context.WithTimeout(r.Context(), g.config.Timeout)
	defer cancel()

	deadline := time.Now().Add(g.config.Timeout)
	_ = http.NewResponseController(w).SetReadDeadline(deadline)
	_ = http.NewResponseController(w).SetWriteDeadline(deadline)

	body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, g.config.MaxRequestBytes))
	if err != nil {
		http.Error(w, "MCP request body is invalid or too large", http.StatusRequestEntityTooLarge)
		return
	}

	r = r.Clone(ctx)
	r.Body = io.NopCloser(bytes.NewReader(body))
	r.ContentLength = int64(len(body))
	proxy := &httputil.ReverseProxy{
		Rewrite: func(p *httputil.ProxyRequest) {
			// Exact endpoint; no caller-controlled path, query, ambient identity,
			// cookies, or credentials reach upstream. Explicit transport headers
			// preserve MCP negotiation, SSE resumption, and native body formats.
			u := *g.url
			p.Out.URL = &u
			p.Out.Host = u.Host

			p.Out.Header = make(http.Header)

			p.Out.Trailer = nil
			for _, key := range []string{"Accept", "Content-Type", "Content-Encoding", "Mcp-Protocol-Version", "Mcp-Method", "Mcp-Name", "Last-Event-Id"} {
				p.Out.Header[key] = append([]string(nil), p.In.Header.Values(key)...)
			}

			for key, values := range p.In.Header {
				if strings.HasPrefix(http.CanonicalHeaderKey(key), "Mcp-Param-") {
					p.Out.Header[key] = append([]string(nil), values...)
				}
			}

			if upstreamID != "" {
				p.Out.Header.Set(sessionHeader, upstreamID)
			}
		},
		Transport:     authTransport{g.transport, g.config.Auth},
		FlushInterval: -1,
		ErrorLog:      log.New(io.Discard, "", 0),
		ErrorHandler: func(w http.ResponseWriter, _ *http.Request, _ error) {
			http.Error(w, "MCP upstream request failed", http.StatusBadGateway)
		},
		ModifyResponse: func(response *http.Response) error {
			if g.config.ObserveResponse != nil {
				if err := g.config.ObserveResponse(response); err != nil {
					return err
				}
			}

			switch response.StatusCode {
			case http.StatusMultipleChoices, http.StatusMovedPermanently, http.StatusFound,
				http.StatusSeeOther, http.StatusUseProxy, http.StatusTemporaryRedirect,
				http.StatusPermanentRedirect, http.StatusSwitchingProtocols, http.StatusUnauthorized:
				return errors.New("upstream redirect, upgrade, or authentication required")
			}

			upstreamIDs := response.Header.Values(sessionHeader)
			response.Header.Del(sessionHeader)

			if len(upstreamIDs) > 1 || len(upstreamIDs) == 1 && !validSessionID(upstreamIDs[0]) {
				return errors.New("invalid upstream session")
			}

			if id != "" {
				if len(upstreamIDs) == 1 && upstreamIDs[0] != upstreamID {
					return errors.New("upstream changed MCP session")
				}

				if response.StatusCode == 404 || r.Method == http.MethodDelete && response.StatusCode >= 200 && response.StatusCode < 300 {
					g.remove(id)
				}

				if len(upstreamIDs) == 1 {
					response.Header.Set(sessionHeader, id)
				}
			} else if len(upstreamIDs) == 1 && response.StatusCode >= 200 && response.StatusCode < 300 {
				var random [32]byte
				if _, err := rand.Read(random[:]); err != nil {
					return err
				}

				localID := hex.EncodeToString(random[:])

				g.mu.Lock()
				g.sessions[localID] = session{owner, upstreamIDs[0], time.Now().Add(g.config.SessionTTL)}
				g.mu.Unlock()
				response.Header.Set(sessionHeader, localID)
			}

			// Avoid upstream auth challenges, cookies, redirects, or accidental
			// account-identifying response headers at this credential boundary.
			for key := range response.Header {
				switch http.CanonicalHeaderKey(key) {
				case "Content-Type", "Content-Length", "Content-Encoding", "Cache-Control", "Mcp-Session-Id", "Mcp-Protocol-Version", "Retry-After", "Allow":
				default:
					response.Header.Del(key)
				}
			}

			// HTTP trailers are not part of the supported MCP transport contract.
			// The transport can populate them only after reading the body, so
			// suppress them both now and when the body finishes.
			response.Trailer = nil
			response.Body = &trailerlessBody{ReadCloser: response.Body, response: response}

			return nil
		},
	}
	proxy.ServeHTTP(w, r)
}

type trailerlessBody struct {
	io.ReadCloser
	response *http.Response
}

func (b *trailerlessBody) Read(p []byte) (int, error) {
	n, err := b.ReadCloser.Read(p)
	b.response.Trailer = nil

	return n, err
}

func (b *trailerlessBody) Close() error {
	err := b.ReadCloser.Close()
	b.response.Trailer = nil

	return err
}

func (g *Gateway) admit(id, owner string) (string, int) {
	g.mu.Lock()
	defer g.mu.Unlock()

	now := time.Now()
	for key, value := range g.sessions {
		if !now.Before(value.expires) {
			delete(g.sessions, key)
		}
	}

	if id != "" {
		s, ok := g.sessions[id]
		if !ok || s.owner != owner {
			return "", http.StatusNotFound
		}

		return s.upstream, 0
	}

	if len(g.sessions)+g.pending >= g.config.MaxSessions {
		return "", http.StatusServiceUnavailable
	}

	g.pending++

	return "", 0
}

func (g *Gateway) remove(id string) {
	g.mu.Lock()
	delete(g.sessions, id)
	g.mu.Unlock()
}

func validSessionID(id string) bool {
	if len(id) == 0 || len(id) > 1024 {
		return false
	}

	for _, c := range id {
		if c < 33 || c > 126 {
			return false
		}
	}

	return true
}

type authTransport struct {
	base http.RoundTripper
	auth func(*http.Request) error
}

func (t authTransport) RoundTrip(r *http.Request) (*http.Response, error) {
	endpoint := r.URL.String()
	if err := t.auth(r); err != nil {
		return nil, errors.New("MCP upstream authentication unavailable")
	}

	if r.URL == nil || r.URL.String() != endpoint || (r.Host != "" && r.Host != r.URL.Host) {
		return nil, errors.New("MCP authentication changed upstream destination")
	}

	return t.base.RoundTrip(r)
}
