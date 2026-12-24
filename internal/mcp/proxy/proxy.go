// Package proxy serves authorized MCP exchanges. Session ownership and
// capacity are shared by the HTTP forwarder and stdio bridge.
package proxy

import (
	"crypto/rand"
	"encoding/hex"
	"errors"
	"net/http"
	"sync"
	"time"

	httpgateway "alloy/internal/http/gateway"
	mcpheaders "alloy/internal/mcp"
	"alloy/internal/mcp/stdio"
)

const DefaultConcurrentRequests = 64

const sessionHeader = mcpheaders.SessionHeader

// Owner snapshots the grant lifetime at request admission.
type Owner struct {
	Key       string
	Revoked   <-chan struct{}
	ExpiresAt time.Time
}

type session struct {
	process  *stdio.Session
	version  string
	owner    string
	upstream string
	expires  time.Time
}

type Gateway struct {
	mu          sync.Mutex
	sessions    map[string]session
	pending     int
	engine      *httpgateway.Exact
	command     *stdio.Command
	limits      *httpgateway.Limits
	stopped     chan struct{}
	children    sync.WaitGroup
	maxSessions int
	sessionTTL  time.Duration
}

func New(config Config) (*Gateway, error) {
	if config.MaxSessions < 0 || config.SessionTTL < 0 {
		return nil, errors.New("invalid MCP session limits")
	}

	if config.Timeout == 0 {
		config.Timeout = 5 * time.Minute
	}

	if config.MaxConcurrentRequests == 0 {
		config.MaxConcurrentRequests = DefaultConcurrentRequests
	}

	if config.MaxSessions == 0 {
		config.MaxSessions = 1024
		if config.Command != nil {
			config.MaxSessions = 16
		}
	}

	if config.SessionTTL == 0 {
		config.SessionTTL = 30 * time.Minute
	}

	g := &Gateway{sessions: make(map[string]session), maxSessions: config.MaxSessions, sessionTTL: config.SessionTTL}
	if config.Command != nil {
		limits, err := httpgateway.NewLimits("MCP", config.Timeout, config.MaxRequestBytes, config.MaxConcurrentRequests)
		if err != nil {
			return nil, err
		}

		g.command = config.Command
		g.limits = limits
		g.stopped = make(chan struct{})

		return g, nil
	}

	engine, err := httpgateway.NewExact(httpgateway.ExactConfig{
		Protocol:              "MCP",
		URL:                   config.URL,
		Auth:                  config.Auth,
		ProtectedHeader:       mcpheaders.ProtocolHeader,
		ObserveResponse:       config.ObserveResponse,
		Timeout:               config.Timeout,
		MaxRequestBytes:       config.MaxRequestBytes,
		MaxConcurrentRequests: config.MaxConcurrentRequests,
	})
	if err != nil {
		return nil, err
	}

	g.engine = engine

	return g, nil
}

func (g *Gateway) Close() {
	if g.engine != nil {
		g.engine.Close()
	}

	g.mu.Lock()

	if g.stopped != nil {
		select {
		case <-g.stopped:
		default:
			close(g.stopped)
		}
	}

	clear(g.sessions)
	g.mu.Unlock()
	g.children.Wait()
}

// ServeHTTP binds session routing to the authenticated client, never its node name.
func (g *Gateway) ServeHTTP(w http.ResponseWriter, r *http.Request, owner Owner) {
	if r.Method != http.MethodPost && r.Method != http.MethodGet && r.Method != http.MethodDelete {
		http.Error(w, "unsupported MCP transport request", http.StatusBadRequest)
		return
	}

	x := &exchangeSession{gateway: g, owner: owner, method: r.Method, header: r.Header}
	if g.command != nil {
		g.limits.ServeExact(w, r, x, x.serveStdio)
		return
	}

	g.engine.Serve(w, r, x)
}

type exchangeSession struct {
	gateway    *Gateway
	owner      Owner
	method, id string
	bound      session
	reserved   bool
	header     http.Header
}

func (x *exchangeSession) Admit() (int, string) {
	ids := x.header.Values(sessionHeader)
	if len(ids) > 1 || len(ids) == 1 && !validSessionID(ids[0]) {
		return http.StatusBadRequest, "invalid MCP session"
	}

	x.id = x.header.Get(sessionHeader)

	bound, status := x.gateway.admit(x.id, x.owner.Key)
	if status != 0 {
		return status, "MCP session unavailable"
	}

	x.bound = bound
	x.reserved = x.id == ""

	return 0, ""
}

func (x *exchangeSession) Release() {
	if x.reserved {
		g := x.gateway
		g.mu.Lock()
		g.pending--
		g.mu.Unlock()
	}
}

func (x *exchangeSession) RequestHeaders() http.Header {
	out := make(http.Header)

	for key, values := range x.header {
		if key = http.CanonicalHeaderKey(key); key != sessionHeader && mcpheaders.ProtocolHeader(key) {
			out[key] = append(out[key], values...)
		}
	}

	if x.bound.upstream != "" {
		out.Set(sessionHeader, x.bound.upstream)
	}

	return out
}

func (x *exchangeSession) FilterResponse(response *http.Response) error {
	g, id, upstreamID := x.gateway, x.id, x.bound.upstream

	if response.StatusCode == http.StatusUnauthorized {
		return errors.New("upstream MCP authentication required")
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

		if response.StatusCode == 404 || x.method == http.MethodDelete && response.StatusCode >= 200 && response.StatusCode < 300 {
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
		g.sessions[localID] = session{owner: x.owner.Key, upstream: upstreamIDs[0], expires: time.Now().Add(g.sessionTTL)}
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

	return nil
}

func (g *Gateway) admit(id, owner string) (session, int) {
	g.mu.Lock()
	defer g.mu.Unlock()

	now := time.Now()
	for key, value := range g.sessions {
		// A stdio session holds capacity until its watcher reaps the child.
		if value.process == nil && !now.Before(value.expires) {
			delete(g.sessions, key)
		}
	}

	if id != "" {
		s, ok := g.sessions[id]
		if !ok || s.owner != owner || !now.Before(s.expires) {
			return session{}, http.StatusNotFound
		}

		return s, 0
	}

	if len(g.sessions)+g.pending >= g.maxSessions {
		return session{}, http.StatusServiceUnavailable
	}

	g.pending++

	return session{}, 0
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
