// Package node connects ordinary Go programs to an Alloy server. The application
// owns its dependencies and process; the node owns its outbound Alloy session.
package node

import (
	"context"
	"errors"
	"fmt"
	"log"
	"net"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"

	upstream "alloy/internal/http"

	"alloy/internal/localstate"
	"alloy/internal/nodesession"
	"alloy/internal/wire"

	"github.com/coder/websocket"
	"github.com/coder/websocket/wsjson"
)

// ErrAlreadyRun means Run has already been called on this instance.
var ErrAlreadyRun = errors.New("alloy node instance has already run")

// Config describes a node and its explicit server binding. It contains no
// upstream credentials, grants, dependency installation, or launch instructions.
type Config struct {
	// ServerName selects a locally published server for this OS user. It cannot be
	// combined with ServerURL or ClientToken; no manual registration is needed.
	ServerName string
	// Name is descriptive metadata, not proof of identity or a unique registration.
	Name string
	// ServerURL is an HTTPS origin, or HTTP on a literal loopback IP or
	// host.docker.internal with an explicit port.
	ServerURL string
	// ClientToken is a protected Alloy credential, never an upstream API key.
	// Empty permits only an anonymous handshake, not provider, MCP, or event access.
	ClientToken string `json:"-"`
}

func (c Config) String() string {
	return "node.Config{credentials:redacted}"
}

func (c Config) GoString() string {
	return c.String()
}

// Node is one outbound session. Construct it with New; do not copy it.
// Its methods are safe to call concurrently. Each instance runs at most once.
type Node struct {
	name      string
	endpoint  string
	serverURL string
	token     string
	ready     chan struct{}
	mu        sync.Mutex
	started   bool
}

// Match the original authority before URL parsers can normalize paths or escapes.
var serverOrigin = regexp.MustCompile(`^https?://(\[[0-9a-fA-F:.]+\]|[a-zA-Z0-9._-]+)(:[0-9]+)?/?$`)

// A numeric final label can be interpreted as a noncanonical IPv4 address
// by URL parsers in native clients. Require a parsed IP in that case.
var numericHostSuffix = regexp.MustCompile(`(?i)(^|\.)([0-9]+|0x[0-9a-f]*)\.?$`)

// New validates configuration without starting processes or making connections.
func New(config Config) (*Node, error) {
	if config.ServerName != "" {
		if config.ServerURL != "" || config.ClientToken != "" {
			return nil, errors.New("ServerName cannot be combined with explicit server credentials")
		}

		root, err := localstate.Root()
		if err != nil {
			return nil, err
		}

		binding, err := localstate.Read(root, config.ServerName)
		if err != nil {
			return nil, fmt.Errorf("resolve local server: %w", err)
		}

		config.ServerURL, config.ClientToken = binding.URL, binding.Token
	}

	if err := nodesession.ValidateName(config.Name); err != nil {
		return nil, err
	}

	u, err := url.Parse(config.ServerURL)
	if err != nil || !serverOrigin.MatchString(config.ServerURL) {
		return nil, errors.New("invalid Alloy server URL")
	}

	host := u.Hostname()
	ip := net.ParseIP(host)
	local := host == "host.docker.internal" || ip.IsLoopback()

	port, portErr := strconv.Atoi(u.Port())
	if (ip == nil && numericHostSuffix.MatchString(host)) ||
		(u.Host[0] == '[' && (ip == nil || !strings.Contains(host, ":"))) ||
		(u.Port() != "" && (portErr != nil || port < 1 || port > 65535)) ||
		(u.Scheme == "http" && (!local || u.Port() == "")) {
		return nil, errors.New("expected an HTTPS server origin or local HTTP with an explicit port")
	}

	for _, c := range config.ClientToken {
		if c < 33 || c > 126 {
			return nil, errors.New("invalid Alloy client token")
		}
	}

	u.Path = ""
	baseURL := u.String()

	u.Path = wire.NodeSessionPath
	if u.Scheme == "https" {
		u.Scheme = "wss"
	} else {
		u.Scheme = "ws"
	}

	return &Node{name: config.Name, endpoint: u.String(), serverURL: baseURL, token: config.ClientToken, ready: make(chan struct{})}, nil
}

// Ready closes after the server accepts the handshake and acknowledges client
// authentication when a token was supplied. It does not prove server identity
// or provider access. It remains closed after disconnection. If startup fails
// it stays open; callers must also observe Run's result or their context.
func (n *Node) Ready() <-chan struct{} {
	return n.ready
}

func (n *Node) String() string {
	return "node.Node{credentials:redacted}"
}

func (n *Node) GoString() string {
	return n.String()
}

// Run connects and blocks until cancellation or disconnection. Caller
// cancellation is a normal stop; connection, handshake, and disconnect failures
// return errors. Run releases its connection before returning and never retries
// or reconnects automatically. A fresh Node is required for another run.
func (n *Node) Run(ctx context.Context) error {
	n.mu.Lock()

	if n.started {
		n.mu.Unlock()
		return ErrAlreadyRun
	}

	n.started = true
	n.mu.Unlock()

	if ctx.Err() != nil {
		return nil
	}

	if err := n.run(ctx); err != nil {
		if ctx.Err() != nil {
			return nil
		}

		return err
	}

	return nil
}

func (n *Node) run(ctx context.Context) error {
	// Do not route connections through environment-configured proxies or
	// follow redirects to a host outside the explicitly selected server.
	client := upstream.Client(0)

	handshakeCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()

	headers := make(http.Header)
	headers.Set("X-Alloy-Node", n.name)

	if n.token != "" {
		headers.Set("Authorization", "Bearer "+n.token)
	}

	conn, resp, err := websocket.Dial(handshakeCtx, n.endpoint, &websocket.DialOptions{HTTPClient: client, HTTPHeader: headers})
	if err != nil {
		if resp != nil && resp.Body != nil {
			_ = resp.Body.Close()
		}

		return fmt.Errorf("connect Alloy node: %w", err)
	}
	defer conn.CloseNow()

	conn.SetReadLimit(wire.MaxNodeSessionBytes)

	hello := wire.NodeSessionMessage{Type: "hello", Version: wire.NodeSessionVersion, Name: n.name}
	if err := wsjson.Write(handshakeCtx, conn, hello); err != nil {
		return fmt.Errorf("send node handshake: %w", err)
	}

	log.Printf("Alloy node handshake: sent hello (name=%q version=%d)", n.name, wire.NodeSessionVersion)

	var welcome wire.NodeSessionMessage
	if err := wsjson.Read(handshakeCtx, conn, &welcome); err != nil {
		return fmt.Errorf("receive node handshake: %w", err)
	}

	if welcome.Type != "welcome" || welcome.Version != wire.NodeSessionVersion {
		return errors.New("unsupported Alloy server handshake")
	}

	if n.token != "" && welcome.Client == "" {
		return errors.New("server did not acknowledge client authentication")
	}

	log.Printf("Alloy node handshake: received welcome (name=%q version=%d client=%q)", n.name, welcome.Version, welcome.Client)

	cancel()
	close(n.ready)

	if _, _, err := conn.Read(ctx); err != nil {
		return fmt.Errorf("alloy node disconnected: %w", err)
	}

	return errors.New("unexpected alloy server message")
}
