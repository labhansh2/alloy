package server

import (
	"context"
	"errors"
	"fmt"
	"log"
	"net"
	"net/http"
	"net/url"
	"sort"
	"time"

	"alloy/internal/wire"
	"alloy/tunnel"
)

// EnableTunnel explicitly publishes authenticated native MCP routes through an
// HTTPS tunnel. Provider routes, health, and node sessions remain local. This
// does not issue tokens, narrow connection grants, or enable remote Node.Run.
// The opener is called only during Run, after authentication preflight.
func (s *Server) EnableTunnel(open tunnel.Opener) error {
	if open == nil {
		return errors.New("a tunnel opener is required")
	}

	s.mu.Lock()
	defer s.mu.Unlock()

	if s.started || s.loggingIn {
		return errors.New("tunnels cannot be configured during login or after Run begins")
	}

	if s.tunnel != nil {
		return errors.New("a tunnel is already configured")
	}

	if s.sameUser {
		return errors.New("public tunneling requires scoped credentials, not full-access local mode")
	}

	s.tunnel = open

	return nil
}

// TunnelURL returns the published HTTPS origin, or empty before tunnel startup.
// Append /v1/mcp/{name}/http for a native MCP endpoint. After shutdown it retains
// the last URL for diagnostics, not as proof that the endpoint is still live.
func (s *Server) TunnelURL() string {
	s.mu.Lock()
	defer s.mu.Unlock()

	return s.tunnelURL
}

// PublicMCPURL returns the published native endpoint for a registered MCP. Wait
// for TunnelReady first. This returns settings, not credentials or a new grant;
// like TunnelURL, it retains its last value after shutdown.
func (s *Server) PublicMCPURL(name string) (string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	if s.mcps[name] == nil {
		return "", errors.New("MCP connection is not registered")
	}

	if s.tunnelURL == "" {
		return "", errors.New("MCP tunnel is not ready")
	}

	return s.tunnelURL + wire.MCPGatewayPath(name), nil
}

// TunnelReady closes after the opener returns a valid HTTPS origin. It remains
// open when tunneling is disabled or startup fails. Observe Run's result and
// cancellation too: Ready is local-listener readiness, not tunnel readiness.
func (s *Server) TunnelReady() <-chan struct{} { return s.tunnelReady }

func (s *Server) serve(ctx context.Context, listener net.Listener, local *publication) error {
	s.mu.Lock()
	open := s.tunnel
	s.mu.Unlock()

	if open == nil {
		return s.serveLocal(ctx, listener, local)
	}

	ctx, cancel := context.WithCancel(ctx)
	defer cancel()

	done := make(chan error, 2)

	go func() { done <- s.serveLocal(ctx, listener, nil) }()
	go func() { done <- s.serveTunnel(ctx, open) }()

	remaining := 2

	var result error
	select {
	case result = <-done:
		remaining--
	case <-ctx.Done():
	}

	cancel()

	for range remaining {
		result = errors.Join(result, <-done)
	}

	return result
}

func (s *Server) serveTunnel(ctx context.Context, open tunnel.Opener) (result error) {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()

	listener, err := (&net.ListenConfig{}).Listen(ctx, "tcp", "127.0.0.1:0")
	if err != nil {
		if ctx.Err() != nil {
			return nil
		}

		return errors.New("cannot bind MCP tunnel ingress")
	}

	mux := http.NewServeMux()
	mux.HandleFunc("GET "+wire.MCPAccessPath("{mcp}"), s.mcpHandler)
	mux.HandleFunc(wire.MCPGatewayPath("{mcp}"), s.mcpHandler)
	server := &http.Server{
		Handler: mux, ReadHeaderTimeout: 5 * time.Second, IdleTimeout: 30 * time.Second,
		WriteTimeout: 30 * time.Second,
		BaseContext:  func(net.Listener) context.Context { return ctx },
	}
	served := make(chan error, 1)

	go func() { served <- server.Serve(listener) }()

	serveRead := false

	defer func() {
		cancel()

		_ = server.Close()

		if !serveRead {
			<-served
		}
	}()

	session, err := open(ctx, "http://"+listener.Addr().String())
	if err != nil {
		if ctx.Err() != nil {
			return nil
		}

		return fmt.Errorf("start MCP tunnel: %w", err)
	}

	if session == nil {
		return errors.New("tunnel opener returned no session")
	}

	var waited chan error

	waitRead := false

	defer func() {
		result = errors.Join(result, session.Close())

		if waited != nil && !waitRead {
			<-waited
		}
	}()

	public, err := url.Parse(session.URL())
	if err != nil || public.Scheme != "https" || public.Hostname() == "" || public.User != nil || public.Path != "" || public.RawQuery != "" || public.ForceQuery || public.Fragment != "" {
		return errors.New("MCP tunnel must publish an HTTPS origin without credentials, path, query, or fragment")
	}

	if ctx.Err() != nil {
		return nil
	}

	s.mu.Lock()
	s.tunnelURL = public.String()
	close(s.tunnelReady)

	names := make([]string, 0, len(s.mcps))
	for name := range s.mcps {
		names = append(names, name)
	}

	s.mu.Unlock()
	sort.Strings(names)

	for _, name := range names {
		log.Printf("Alloy public MCP %q: %s%s (Alloy bearer token required)", name, public.String(), wire.MCPGatewayPath(name))
	}

	waited = make(chan error, 1)

	go func() { waited <- session.Wait() }()

	select {
	case <-ctx.Done():
		return nil
	case err := <-waited:
		waitRead = true

		if ctx.Err() != nil {
			return nil
		}

		if err == nil {
			err = errors.New("tunnel stopped unexpectedly")
		}

		return fmt.Errorf("MCP tunnel failed: %w", err)
	case err := <-served:
		serveRead = true

		if ctx.Err() != nil {
			return nil
		}

		return fmt.Errorf("serve MCP tunnel ingress: %w", err)
	}
}
