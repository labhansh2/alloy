// Package server constructs and runs Alloy servers. Networking and protocol
// setup belong to the server, not to the application that starts it.
package server

import (
	"context"
	"errors"
	"fmt"
	"log"
	"log/slog"
	"net"
	"net/http"
	"sync"
	"time"

	"alloy/credentials"
	"alloy/internal/events"
	"alloy/internal/events/wire"
	harnesswire "alloy/internal/harness/wire"
	httpgateway "alloy/internal/http/gateway"
	mcpproxy "alloy/internal/mcp/proxy"
	mcpwire "alloy/internal/mcp/wire"
	"alloy/internal/nodesession"
	providerproxy "alloy/internal/provider/proxy"
	providerwire "alloy/internal/provider/wire"
	httpwire "alloy/internal/service/wire"
	"alloy/service"
	"alloy/tunnel"
)

// ErrAlreadyRun means Run has already been called on this instance.
var ErrAlreadyRun = errors.New("alloy server instance has already run")

// Server is one local Alloy server instance. Construct it with New.
// Its methods are safe to call concurrently; a Server must not be copied.
// An instance can run only once, even if startup fails.
type Server struct {
	mu               sync.Mutex
	started          bool
	loggingIn        bool
	addr             string
	ready            chan struct{}
	providers        map[string]*providerproxy.Gateway
	httpServices     map[string]*httpgateway.Gateway
	authNamespace    string
	authProfiles     map[string]service.Auth
	authRuntimes     map[string]*authRuntime
	resourceAuth     map[string]string
	authStores       map[string]credentials.Store
	authDrivers      map[string]service.DriverFactory
	clients          map[[32]byte]clientBinding
	setups           map[string]providerSetup
	mcps             map[string]*mcpproxy.Gateway
	mcpSetups        map[string]mcpSetup
	tunnel           tunnel.Opener
	tunnelURL        string
	tunnelReady      chan struct{}
	eventPath        string
	events           *events.Runtime
	eventLogger      *slog.Logger
	eventLogSubjects map[string]bool
	harnessProfiles  map[string]harnessProfile
	localEnabled     bool
	localDigest      [32]byte
	connectedNodes   map[uint64]ConnectedNode
	nextSession      uint64
}

// New creates an instance without opening sockets, starting goroutines, reading
// credentials, or writing files. Call Run to start it.
func New(options ...Option) *Server {
	s := &Server{ready: make(chan struct{}), tunnelReady: make(chan struct{})}
	for _, option := range options {
		option(s)
	}

	return s
}

// Addr returns the bound local address, or an empty string before startup.
// After shutdown it retains the last address; it is not a liveness check.
func (s *Server) Addr() string {
	s.mu.Lock()
	defer s.mu.Unlock()

	return s.addr
}

// Ready closes once the listener is bound and serving is starting. It stays
// closed after shutdown. If startup fails it never closes, so callers waiting
// for readiness must also observe Run's result or their own context.
func (s *Server) Ready() <-chan struct{} {
	return s.ready
}

// Run starts the local loopback server on an available port and blocks until
// ctx is canceled or serving fails. EnableTunnel can additionally publish the
// MCP-only surface through HTTPS. Cancellation is a normal stop and returns nil.
// Startup and serving errors are returned to the caller. Run shuts down its
// listener, ends pending delivery requests, and closes the event store before
// returning.
//
// The server exposes only explicitly registered native connections to clients
// with matching grants. Anonymous local sessions remain handshake-only; names
// alone are not authenticated identities. There are no administrative endpoints.
func (s *Server) Run(ctx context.Context) error {
	s.mu.Lock()

	if s.started {
		s.mu.Unlock()
		return ErrAlreadyRun
	}

	if s.loggingIn {
		s.mu.Unlock()
		return errors.New("connection login is in progress")
	}

	s.started = true
	missingMCP := s.tunnel != nil && len(s.mcps) == 0

	s.mu.Unlock()
	defer s.closeGateways()

	if ctx.Err() != nil {
		return nil
	}

	if missingMCP {
		return errors.New("an MCP tunnel requires at least one registered MCP connection")
	}

	// Preserve legacy callback preflight. Declarative services are independently
	// unavailable until setup, rather than blocking unrelated server capabilities.
	if err := s.checkLegacyAuth(ctx); err != nil {
		if ctx.Err() != nil {
			return nil
		}

		return err
	}

	s.warnAuth(ctx)

	listener, err := (&net.ListenConfig{}).Listen(ctx, "tcp", "127.0.0.1:0")
	if err != nil {
		if ctx.Err() != nil {
			return nil
		}

		return fmt.Errorf("start alloy server: %w", err)
	}

	defer listener.Close()

	s.events = events.NewRuntime(s.eventPath)
	if s.eventPath != "" {
		if _, err := s.events.OpenStore(ctx); err != nil {
			if ctx.Err() != nil {
				return nil
			}

			return err
		}
	}

	return errors.Join(s.serve(ctx, listener), s.events.Close())
}

func (s *Server) serveLocal(ctx context.Context, listener net.Listener) error {
	sessions := nodesession.NewHandler(ctx)

	sessions.Authenticate = s.authenticate

	sessions.OnConnect = s.trackNode
	defer sessions.Close()

	mux := http.NewServeMux()
	mux.HandleFunc("POST "+wire.PublishPath, s.publishEvent)
	mux.HandleFunc("POST "+wire.SubscribePath, s.subscribeEvent)
	mux.HandleFunc("POST "+wire.ClaimPath, s.claimEvent)
	mux.HandleFunc("POST "+wire.FinishPath, s.finishEvent)
	mux.Handle("GET "+nodesession.Path, sessions)
	mux.HandleFunc("GET "+harnesswire.Prefix+"{profile}", s.harnessProfileHandler)
	mux.HandleFunc("GET "+providerwire.Prefix+"{provider}", s.providerHandler)
	mux.HandleFunc(providerwire.Prefix+"{provider}/http/{path...}", s.providerHandler)
	mux.HandleFunc("GET "+mcpwire.Prefix+"{mcp}", s.mcpHandler)
	mux.HandleFunc(mcpwire.Prefix+"{mcp}/http", s.mcpHandler)
	mux.HandleFunc("GET "+httpwire.Prefix+"{service}", s.httpHandler)
	mux.HandleFunc(httpwire.Prefix+"{service}/http/{path...}", s.httpHandler)
	mux.HandleFunc("GET /health", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		_, _ = w.Write([]byte("ok\n"))
	})

	// A canceled node poll can leave a speculative dial connected without
	// sending a request. Close those sockets on shutdown; let active HTTP
	// exchanges drain normally.
	var connectionsMu sync.Mutex

	newConnections := make(map[net.Conn]struct{})
	stopping := false

	httpServer := &http.Server{
		Handler:           mux,
		ReadHeaderTimeout: 5 * time.Second,
		IdleTimeout:       30 * time.Second,
		WriteTimeout:      30 * time.Second,
		BaseContext: func(net.Listener) context.Context {
			return ctx
		},
		ConnState: func(conn net.Conn, state http.ConnState) {
			connectionsMu.Lock()
			defer connectionsMu.Unlock()

			switch {
			case state != http.StateNew:
				delete(newConnections, conn)
			case stopping:
				_ = conn.Close()
			default:
				newConnections[conn] = struct{}{}
			}
		},
	}
	defer httpServer.Close()

	httpServer.RegisterOnShutdown(func() {
		connectionsMu.Lock()
		defer connectionsMu.Unlock()

		stopping = true

		for conn := range newConnections {
			_ = conn.Close()
		}
	})

	done := make(chan error, 1)

	go func() {
		done <- httpServer.Serve(listener)
	}()

	s.mu.Lock()
	s.addr = listener.Addr().String()
	close(s.ready)
	s.mu.Unlock()
	log.Printf("Alloy server: http://%s", s.Addr())

	select {
	case err := <-done:
		return fmt.Errorf("serve alloy server: %w", err)
	case <-ctx.Done():
		shutdownCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()

		shutdownErr := httpServer.Shutdown(shutdownCtx)
		if shutdownErr != nil {
			// A timed-out drain must not leave the listener or connections alive.
			_ = httpServer.Close()
		}

		serveErr := <-done
		if errors.Is(serveErr, http.ErrServerClosed) {
			serveErr = nil
		}

		if err := errors.Join(shutdownErr, serveErr); err != nil {
			return fmt.Errorf("stop alloy server: %w", err)
		}

		return nil
	}
}

func (s *Server) closeGateways() {
	s.mu.Lock()
	defer s.mu.Unlock()

	for _, gateway := range s.httpServices {
		gateway.Close()
	}

	for _, gateway := range s.providers {
		gateway.Close()
	}

	for _, gateway := range s.mcps {
		gateway.Close()
	}
}
