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
	"net/netip"
	"sync"
	"time"

	"alloy/credentials"
	"alloy/internal/events"
	"alloy/internal/wire"

	mcpproxy "alloy/internal/mcp/proxy"

	"alloy/internal/nodesession"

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
	listenAddr       string
	ready            chan struct{}
	alias            string
	namespace        string
	namespaceSet     bool
	storageDir       string
	authProfiles     map[string]service.Auth
	authRuntimes     map[string]*authRuntime
	resourceAuth     map[string]string
	authStores       map[string]credentials.Store
	authDrivers      map[string]service.DriverFactory
	clients          map[[32]byte]principal
	mcps             map[string]*mcpproxy.Gateway
	httpConnections  map[string]*httpConnection
	tunnel           tunnel.Opener
	tunnelURL        string
	tunnelReady      chan struct{}
	eventPath        string
	events           *events.Runtime
	eventLogger      *slog.Logger
	eventLogSubjects map[string]bool
	harnessProfiles  map[string]harnessProfile
	sameUser         bool
	invalidAccess    bool
	localDigest      *[32]byte
	localGeneration  string
	connectedNodes   map[uint64]ConnectedNode
	nextSession      uint64
}

// New creates an instance without opening sockets, starting goroutines, reading
// credentials, or writing files. Call Run to start it.
func New(options ...Option) *Server {
	s := &Server{listenAddr: "127.0.0.1:0", ready: make(chan struct{}), tunnelReady: make(chan struct{})}
	for _, option := range options {
		option(s)
	}

	if !s.namespaceSet {
		s.namespace = s.alias
	}

	return s
}

// WithListenAddr selects the HTTP listener. Supply a literal IP and port;
// port zero chooses an available port. Run rejects non-loopback SameUser
// bindings. Protect remote traffic with a trusted TLS proxy.
func WithListenAddr(address string) Option {
	return func(s *Server) { s.listenAddr = address }
}

// Addr returns the bound local address, or an empty string before startup.
// After shutdown it retains the last address; it is not a liveness check.
func (s *Server) Addr() string {
	s.mu.Lock()
	defer s.mu.Unlock()

	return s.addr
}

// Ready closes after local startup, including any same-user publication. It stays
// closed after shutdown. If startup fails it never closes, so callers waiting
// for readiness must also observe Run's result or their own context.
func (s *Server) Ready() <-chan struct{} {
	return s.ready
}

// Run starts the configured HTTP listener and blocks until
// ctx is canceled or serving fails. EnableTunnel can additionally publish the
// MCP-only surface through HTTPS. Cancellation is a normal stop and returns nil.
// Startup and serving errors are returned to the caller. Run shuts down its
// listener, ends pending delivery requests, and closes the event store before
// returning. With same-user access it withdraws discovery before shutdown and
// holds the name until cleanup completes.
//
// The server exposes only explicitly registered native connections to clients
// with matching grants. Anonymous local sessions remain handshake-only; names
// alone are not authenticated identities. There are no administrative endpoints.
func (s *Server) Run(ctx context.Context) error {
	return s.run(ctx, (&net.ListenConfig{}).Listen)
}

func (s *Server) run(ctx context.Context, listen func(context.Context, string, string) (net.Listener, error)) (result error) {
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

	var (
		local    *publication
		listener net.Listener
	)

	defer func() {
		if listener != nil {
			if err := listener.Close(); err != nil && !errors.Is(err, net.ErrClosed) {
				result = errors.Join(result, err)
			}
		}

		if s.events != nil {
			result = errors.Join(result, s.events.Close())
		}

		s.closeGateways()

		if local != nil {
			s.mu.Lock()
			s.localDigest = nil
			s.mu.Unlock()

			result = errors.Join(result, local.reservation.Close())
		}
	}()

	if ctx.Err() != nil {
		return nil
	}

	if s.invalidAccess {
		return errors.New("invalid or repeated access policy")
	}

	address, err := netip.ParseAddrPort(s.listenAddr)
	if err != nil || address.Addr().Zone() != "" {
		return errors.New("listen address requires a literal IP and port")
	}

	if s.sameUser && !address.Addr().IsLoopback() {
		return errors.New("same-user access requires a loopback listener")
	}

	if s.sameUser && s.tunnel != nil {
		return errors.New("same-user access cannot be combined with a public tunnel")
	}

	if missingMCP {
		return errors.New("an MCP tunnel requires at least one registered MCP connection")
	}

	if s.sameUser {
		var err error

		local, err = s.reserveLocal()
		if err != nil {
			return err
		}

		if err := s.installLocalDigest(local.token); err != nil {
			return err
		}
	}

	if ctx.Err() != nil {
		return nil
	}

	eventPath, err := s.resolveEventPath(ctx)
	if err != nil {
		if ctx.Err() != nil && errors.Is(err, ctx.Err()) {
			return nil
		}

		return err
	}

	s.warnAuth(ctx)

	if ctx.Err() != nil {
		return nil
	}

	listener, err = listen(ctx, "tcp", address.String())
	if err != nil {
		if ctx.Err() != nil {
			return nil
		}

		return fmt.Errorf("start alloy server: %w", err)
	}

	if ctx.Err() != nil {
		return nil
	}

	s.events = events.NewRuntime(eventPath)

	if eventPath != "" {
		if _, err := s.events.OpenStore(ctx); err != nil {
			if ctx.Err() != nil {
				return nil
			}

			return err
		}
	}

	return s.serve(ctx, listener, local)
}

func (s *Server) serveLocal(ctx context.Context, listener net.Listener, local *publication) (result error) {
	if ctx.Err() != nil {
		return nil
	}

	// End admitted work after the binding is withdrawn, even if the caller
	// has already canceled the Run context.
	serveCtx, cancelRequests := context.WithCancel(context.WithoutCancel(ctx))
	sessions := nodesession.NewHandler(serveCtx)

	sessions.Authenticate = func(r *http.Request) (string, bool) {
		client, ok := s.authenticate(r)
		return client.name, ok
	}

	sessions.OnConnect = s.trackNode
	defer sessions.Close()

	mux := http.NewServeMux()
	mux.HandleFunc("POST "+wire.PublishPath, s.publishEvent)
	mux.HandleFunc("POST "+wire.SubscribePath, s.subscribeEvent)
	mux.HandleFunc("POST "+wire.ClaimPath, s.claimEvent)
	mux.HandleFunc("POST "+wire.FinishPath, s.finishEvent)
	mux.Handle("GET "+wire.NodeSessionPath, sessions)
	mux.HandleFunc("GET "+wire.HarnessProfilePrefix+"{profile}", s.harnessProfileHandler)
	mux.HandleFunc("GET "+wire.ProviderAccessPath("{provider}"), s.providerHandler)
	mux.HandleFunc(wire.ProviderGatewayPath("{provider}")+"/{path...}", s.providerHandler)
	mux.HandleFunc("GET "+wire.MCPAccessPath("{mcp}"), s.mcpHandler)
	mux.HandleFunc(wire.MCPGatewayPath("{mcp}"), s.mcpHandler)
	mux.HandleFunc("GET "+wire.HTTPAccessPath("{service}"), s.httpHandler)
	mux.HandleFunc(wire.HTTPGatewayPath("{service}")+"/{path...}", s.httpHandler)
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
			return serveCtx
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

	httpServer.RegisterOnShutdown(func() {
		connectionsMu.Lock()
		defer connectionsMu.Unlock()

		stopping = true

		for conn := range newConnections {
			_ = conn.Close()
		}
	})

	accepting := &acceptingListener{Listener: listener, ready: make(chan struct{})}
	done := make(chan error, 1)

	go func() {
		done <- httpServer.Serve(accepting)
	}()

	defer func() {
		if local != nil {
			result = errors.Join(result, local.reservation.Withdraw())
		}

		cancelRequests()

		shutdownCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()

		if err := httpServer.Shutdown(shutdownCtx); err != nil {
			result = errors.Join(result, fmt.Errorf("stop alloy server: %w", err), httpServer.Close())
		}

		if done != nil {
			if err := <-done; !errors.Is(err, http.ErrServerClosed) {
				result = errors.Join(result, fmt.Errorf("serve alloy server: %w", err))
			}
		}
	}()

	select {
	case err := <-done:
		done = nil
		return fmt.Errorf("serve alloy server: %w", err)
	case <-ctx.Done():
		return nil
	case <-accepting.ready:
	}

	if ctx.Err() != nil {
		return nil
	}

	addr := listener.Addr().String()
	if local != nil {
		err := local.reservation.Publish("http://"+addr, local.token)
		local.token = ""

		if err != nil {
			return fmt.Errorf("publish local server: %w", err)
		}
	}

	select {
	case err := <-done:
		done = nil
		return fmt.Errorf("serve alloy server: %w", err)
	default:
	}

	if ctx.Err() != nil {
		return nil
	}

	s.mu.Lock()

	s.addr = addr
	if local != nil {
		s.localGeneration = local.reservation.Generation()
	}

	close(s.ready)
	s.mu.Unlock()
	log.Printf("Alloy server: http://%s", addr)

	select {
	case err := <-done:
		done = nil
		return fmt.Errorf("serve alloy server: %w", err)
	case <-ctx.Done():
		return nil
	}
}

// Accept is called after net/http has prepared to serve and owns the listener.
type acceptingListener struct {
	net.Listener
	ready chan struct{}
	once  sync.Once
}

func (l *acceptingListener) Accept() (net.Conn, error) {
	l.once.Do(func() { close(l.ready) })
	return l.Listener.Accept()
}

func (s *Server) closeGateways() {
	s.mu.Lock()
	defer s.mu.Unlock()

	for _, connection := range s.httpConnections {
		connection.gateway.Close()
	}

	for _, gateway := range s.mcps {
		gateway.Close()
	}
}
