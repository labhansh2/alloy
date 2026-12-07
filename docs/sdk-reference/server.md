# Package `server`

Import `alloy/server`. A `Server` coordinates registered connections, client access, and durable events. Methods are concurrent-safe; do not copy a server. See [server mechanics](../server.md#current-server-request-processing) for forwarding and storage behavior.

## Construction and lifecycle

```go
func New() *Server
func (s *Server) Run(ctx context.Context) error
func (s *Server) Ready() <-chan struct{}
func (s *Server) Addr() string
```

`New` performs no I/O or background work. `Run` performs configured auth checks, binds `127.0.0.1` on an available port, and blocks until cancellation/failure. Caller cancellation normally returns nil; startup/serving/shutdown failures are returned. An instance runs once, even after failed startup; repeat calls return `ErrAlreadyRun`.

`Ready` closes after binding, stays closed after shutdown, and never closes on startup failure. Observe `Run`'s result/context as well. `Addr` is empty before binding and retains its last value after shutdown; neither is a continuing liveness check.

## Registration and grants

```go
func (s *Server) AddProvider(name string, config provider.Config) error
func (s *Server) AddMCP(name string, config mcp.Config) error
func (s *Server) AddHarnessProfile(name string, profile harness.Profile) error
func (s *Server) AddClient(name string, config Client) error

type Client struct {
    Token           string
    Providers       []string
    MCP             []string
    HarnessProfiles []string
    Events          EventGrants
    ExpiresAt       time.Time
}
type EventGrants struct {
    Publish   []string
    Subscribe []string
}
```

Register connections before profiles/clients that reference them. These methods reject changes during login or once startup begins. Registration does not grant access, inspect an upstream catalog, execute projects, or start login. Profiles require separate grants for the profile and all dependencies. Empty grant lists grant nothing; event grants name exact subjects independently by direction.

Client names and tokens must be unique. Tokens require 32–4096 printable non-whitespace ASCII characters; generate them randomly. The registry stores hashes, not plaintext. Expiry must be in the future if set; zero lasts until revocation/process exit. `Client.String()` and `GoString()` redact the token, which is also excluded from JSON; ordinary application configuration/logging is still sensitive.

```go
func (s *Server) RevokeClient(name string) bool
func (s *Server) EnableLocalAccess(token string) error
func (s *Server) ConnectedNodes() []ConnectedNode

type ConnectedNode struct {
    Name        string
    ConnectedAt time.Time
}
```

`RevokeClient` returns whether a binding existed and denies new authenticated operations, not already admitted work or existing idle handshake sessions. `EnableLocalAccess` opts into full same-user authority before startup/outside login and cannot coexist with public tunneling. Keep its token in OS-user-private storage, never remote/container configuration. See [same-user authority](../security.md#same-user-cli-servers).

`ConnectedNodes` snapshots observed live handshakes, not all SDK consumers, registered definitions, or running processes. Names are descriptive metadata.

## Explicit authentication

```go
type LoginOptions = provider.LoginOptions
func (s *Server) Login(ctx context.Context, options LoginOptions) error
func (s *Server) CheckAuth(ctx context.Context) error
```

Call `Login` before `Run`; provider/MCP callbacks run sequentially, collect failures, and stop further work on cancellation. Connections without login callbacks use their checks when present. `Method` is integration-specific. Login does not grant client access.

`CheckAuth` checks configured credentials without opening a listener or initiating browser consent. Integration checks may only validate local availability/syntax; they do not universally prove entitlement. Normal SDK `Run` performs preflight; the CLI's startup-without-login behavior is separately configured application behavior.

## Event storage and logging

```go
func (s *Server) SetEventStorePath(path string) error
func (s *Server) SetEventLogger(logger *slog.Logger, subjects ...string) error
```

`SetEventStorePath` selects a local SQLite file before `Run`; the path must be nonempty. The default is `alloy/events/events.sqlite` under the OS user config directory. The default opens on first event use; an explicitly selected path opens during startup. Use separate paths for independent servers and one owning server per database.

`SetEventLogger` requires a nonnil logger and at least one exact subject, before `Run` and outside login. It logs accepted IDs/subjects, never payloads, best-effort after commit. The caller owns the destination; this is not an acknowledgment journal. See [event coordination](../server.md#event-coordination-and-storage) and [node delivery semantics](node.md#durable-events).

## Public MCP exposure

```go
func (s *Server) EnableTunnel(open tunnel.Opener) error
func (s *Server) TunnelReady() <-chan struct{}
func (s *Server) TunnelURL() string
func (s *Server) PublicMCPURL(name string) (string, error)
```

Configure a nonnil opener before `Run`/outside login. It starts only during `Run`, after auth preflight, and requires at least one MCP registration. Only MCP access/native routes are published; provider/event/health/session routes remain local.

`TunnelReady` closes on a validated HTTPS origin; it stays open when disabled or startup fails. Observe `Run`/context as well. `TunnelURL` and registered `PublicMCPURL` retain last values after shutdown, not proof of liveness. Local `Ready`/`Addr` retain their separate meanings. Tunnel failure stops the server; cancellation closes its owned session. See [tunnel API](tunnel.md).
