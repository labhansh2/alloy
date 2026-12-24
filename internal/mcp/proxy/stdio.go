package proxy

import (
	"crypto/rand"
	"encoding/json"
	"io"
	"mime"
	"net/http"
	"time"

	"alloy/internal/mcp/stdio"
	"github.com/modelcontextprotocol/go-sdk/jsonrpc"
	native "github.com/modelcontextprotocol/go-sdk/mcp"
)

func (x *exchangeSession) serveStdio(w http.ResponseWriter, r *http.Request) {
	if r.Header.Get("Content-Encoding") != "" || len(r.Header.Values("Mcp-Protocol-Version")) > 1 {
		http.Error(w, "invalid MCP transport headers", http.StatusBadRequest)
		return
	}

	if x.id != "" {
		if version := r.Header.Get("Mcp-Protocol-Version"); version != "" && version != x.bound.version {
			http.Error(w, "MCP version mismatch", http.StatusBadRequest)
			return
		}
	} else if r.Method != http.MethodPost {
		http.Error(w, "MCP session required", http.StatusBadRequest)
		return
	}

	switch r.Method {
	case http.MethodDelete:
		x.bound.process.Stop()
		<-x.bound.process.Done()
		x.gateway.remove(x.id)
		w.WriteHeader(http.StatusNoContent)
	case http.MethodGet:
		x.bound.process.Serve(w, r, nil)
	case http.MethodPost:
		media, _, err := mime.ParseMediaType(r.Header.Get("Content-Type"))
		if err != nil || media != "application/json" {
			http.Error(w, "expected application/json", http.StatusUnsupportedMediaType)
			return
		}

		body, _ := io.ReadAll(r.Body) // already buffered and bounded by gateway.Limits

		msg, err := jsonrpc.DecodeMessage(body)
		if err != nil {
			http.Error(w, "invalid MCP message", http.StatusBadRequest)
			return
		}

		req, isRequest := msg.(*jsonrpc.Request)
		if x.id == "" {
			// The stateful bridge uses initialize. Modern clients probe with
			// server/discover first and fall back without starting a child.
			if !isRequest || req.Method != "initialize" || !req.IsCall() {
				http.Error(w, "MCP initialization required", http.StatusBadRequest)
				return
			}

			x.initialize(w, r, req)

			return
		}

		if isRequest && (req.Method == "" || req.Method == "initialize" || req.Method == "server/discover") {
			http.Error(w, "invalid MCP request for session", http.StatusBadRequest)
			return
		}

		x.bound.process.Serve(w, r, msg)
	}
}

func (x *exchangeSession) initialize(w http.ResponseWriter, r *http.Request, req *jsonrpc.Request) {
	var params native.InitializeParams
	if json.Unmarshal(req.Params, &params) != nil || params.ProtocolVersion == "" ||
		params.ClientInfo == nil || params.ClientInfo.Name == "" || params.ClientInfo.Version == "" || params.Capabilities == nil {
		http.Error(w, "invalid MCP initialization", http.StatusBadRequest)
		return
	}

	g := x.gateway

	expires := time.Now().Add(g.sessionTTL)
	if !x.owner.ExpiresAt.IsZero() && x.owner.ExpiresAt.Before(expires) {
		expires = x.owner.ExpiresAt
		if !time.Now().Before(expires) {
			http.Error(w, "MCP access expired", http.StatusForbidden)
			return
		}
	}

	// Reserve a child under the same lock as Close. Never hold the gateway
	// lock while starting a program, waiting for a reply, or reaping it.
	g.mu.Lock()

	select {
	case <-g.stopped:
		g.mu.Unlock()
		http.Error(w, "MCP gateway stopped", http.StatusServiceUnavailable)

		return
	case <-x.owner.Revoked:
		g.mu.Unlock()
		http.Error(w, "MCP access revoked", http.StatusForbidden)

		return
	default:
		g.children.Add(1)
	}

	g.mu.Unlock()

	child, err := g.command.Start(r.Context())
	if err != nil {
		g.children.Done()
		http.Error(w, "cannot start stdio MCP", http.StatusBadGateway)

		return
	}

	id := rand.Text()
	go g.watch(id, child, expires, x.owner.Revoked)

	committed := false

	defer func() {
		if !committed {
			child.Stop()
			<-child.Done()
		}
	}()

	res, err := child.Initialize(r.Context(), req)
	if err != nil {
		http.Error(w, "stdio MCP initialization failed", http.StatusBadGateway)
		return
	}

	data, err := jsonrpc.EncodeMessage(res)
	if err != nil {
		http.Error(w, "invalid MCP reply", http.StatusBadGateway)
		return
	}

	if res.Error == nil {
		var (
			result   native.InitializeResult
			stateful native.StreamableServerTransport
		)

		if json.Unmarshal(res.Result, &result) != nil || result.ServerInfo == nil || result.Capabilities == nil ||
			!stateful.SupportsProtocolVersion(result.ProtocolVersion) {
			http.Error(w, "invalid stateful MCP negotiation", http.StatusBadGateway)
			return
		}

		g.mu.Lock()

		select {
		case <-x.owner.Revoked:
			g.mu.Unlock()
			http.Error(w, "MCP access revoked", http.StatusForbidden)

			return
		case <-child.Done():
			g.mu.Unlock()
			http.Error(w, "stdio MCP exited", http.StatusBadGateway)

			return
		default:
		}

		g.sessions[id] = session{owner: x.owner.Key, expires: expires, process: child, version: result.ProtocolVersion}
		g.pending--
		x.reserved = false

		g.mu.Unlock()
		w.Header().Set(sessionHeader, id)
	}

	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Content-Type", "application/json")
	_, err = w.Write(data)
	committed = res.Error == nil && err == nil && r.Context().Err() == nil
}

func (g *Gateway) watch(id string, child *stdio.Session, expires time.Time, revoked <-chan struct{}) {
	defer g.children.Done()

	timer := time.NewTimer(time.Until(expires))
	defer timer.Stop()

	select {
	case <-g.stopped:
	case <-timer.C:
	case <-revoked:
	case <-child.Done():
	}

	child.Stop()
	<-child.Done()
	g.remove(id)
}
