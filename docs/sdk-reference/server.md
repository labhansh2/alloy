# Package `server`

Import `alloy/server`. A `Server` coordinates registered connections, client access, and durable events. Methods are concurrent-safe; do not copy a server. See [server mechanics](../server.md#current-server-request-processing) for forwarding and storage behavior.

## Construction and lifecycle

```go
type Option func(*Server)
func New(options ...Option) *Server
func WithName(name string) Option
func WithCredentialStore(id string, store credentials.Store) Option
func WithAuthDriver(name string, factory service.DriverFactory) Option
func (s *Server) Run(ctx context.Context) error
func (s *Server) Ready() <-chan struct{}
func (s *Server) Addr() string
```

`New` and built-in options perform no I/O or background work. `WithName` selects a stable managed-credential namespace, not remote identity. Store/driver options inject Go runtime dependencies separately from declarations. Store IDs are named profile IDs or `http/<name>`, `provider/<name>`, `mcp/<name>` for inline auth; use separate records per selected ID/account.

`Run` performs legacy callback auth checks, reports nonfatal declarative-auth warnings without renewing, binds `127.0.0.1` on an available port, and blocks until cancellation/failure. Declarative capabilities can remain unavailable pending setup; mixed legacy registrations still retain fatal preflight. Caller cancellation normally returns nil; startup/serving/shutdown failures are returned. An instance runs once, even after failed startup; repeat calls return `ErrAlreadyRun`.

`Ready` closes after binding, stays closed after shutdown, and never closes on startup failure. Observe `Run`'s result/context as well. `Addr` is empty before binding and retains its last value after shutdown; neither is a continuing liveness check.

## Registration and grants

```go
func (s *Server) AddHTTP(name string, config service.HTTP) error
func (s *Server) AddAuth(name string, declaration service.Auth) error
func (s *Server) AddProvider(name string, config provider.Config) error
func (s *Server) AddMCP(name string, config mcp.Config) error
func (s *Server) AddHarnessProfile(name string, profile harness.Profile) error
func (s *Server) AddClient(name string, config Client) error

type Client struct {
    Token           string
    Providers       []string
    HTTP            []string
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

Register auth declarations before references, and connections before harness profiles/clients that reference them. These methods reject changes during login or once startup begins. Registration does not grant access, inspect an upstream catalog, execute projects, or start login. Trusted driver factories may construct side-effect-free runtime objects; no lifecycle method is called during registration. Harness profiles require separate grants for the profile and all dependencies. HTTP/provider/MCP grants are independent; empty grant lists grant nothing. Event grants name exact subjects independently by direction.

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
func (s *Server) LoginAuth(ctx context.Context, options service.LoginOptions, selections ...string) error
func (s *Server) AuthStatus(ctx context.Context, resource string) (service.Status, error)
func (s *Server) LogoutAuth(ctx context.Context, selection string) ([]string, error)
```

`LoginAuth` sets up declarative profiles/resources sequentially and deduplicates shared selections. Select bound profile IDs or `http/name`, `provider/name`, `mcp/name`; no selections means all bound declarations. Valid credentials are reused; `Replace` requests supported replacement. It can run alongside `Run` without restarting capabilities. Unknown/unbound selections fail; setup operations within a server do not overlap. Driver errors are sanitized, preserving [safe setup/unavailability errors](service.md#setup-status-and-errors). Cancellation stops further setup; failures otherwise accumulate.

`AuthStatus` accepts a declarative resource ID or bound profile ID and reads local state only, never refreshing or initiating login. `LogoutAuth` accepts a managed profile/resource, removes its local record through optional store deletion, and returns sorted affected resource IDs. It does not revoke upstream authority or recall in-flight credentials; environment/external-only sources have no managed record to delete.

Call legacy `Login` before `Run`; with an empty method it first calls `LoginAuth`, then provider/MCP callbacks run sequentially, collecting failures. Connections without login callbacks use their checks when present. Nonempty method overrides are rejected when declarations are bound; select declarative methods in configuration instead. Login changes credentials, not client grants.

`CheckAuth` combines nonrenewing declaration inspection with legacy checks, which may refresh, and reports missing/unavailable status. It does not open a listener or initiate browser consent, and does not universally prove remote entitlement. Use `AuthStatus` for nonrenewing inspection of a single declaration. `Run` retains fatal preflight only for legacy callbacks; the CLI's catalog composition is separate application behavior.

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

Configure a nonnil opener before `Run`/outside login. It starts only during `Run`, after startup auth handling, and requires at least one MCP registration. Only MCP access/native routes are published; HTTP/provider/event/health/session routes remain local.

`TunnelReady` closes on a validated HTTPS origin; it stays open when disabled or startup fails. Observe `Run`/context as well. `TunnelURL` and registered `PublicMCPURL` retain last values after shutdown, not proof of liveness. Local `Ready`/`Addr` retain their separate meanings. Tunnel failure stops the server; cancellation closes its owned session. See [tunnel API](tunnel.md).
