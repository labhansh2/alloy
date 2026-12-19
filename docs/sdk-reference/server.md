# Go server

Import `alloy/server`. A server owns registrations, client grants, credential coordination and durable events. Methods are safe for concurrent use. Do not copy a server.

Configure the server before calling `Run`. Register named auth profiles first, resources second, then harness profiles and clients. Set any event storage and tunnel options before startup. Finish [setup](#explicit-authentication) before calling `Run`, or start it after the server is running. `Run` rejects startup during an active login on the same server instance.

## Construction and lifecycle

```go
type Option func(*Server)
func New(options ...Option) *Server
func WithName(name string) Option
func WithStorageNamespace(namespace string) Option
func WithAccess(policy Access) Option
func SameUser() Access
func WithCredentialStore(id string, store credentials.Store) Option
func WithAuthDriver(name string, factory service.DriverFactory) Option
```

Construction performs no I/O or background work. `WithName` sets the alias and defaults the storage namespace to the same value. It grants no access and publishes no endpoint. `WithStorageNamespace` overrides the namespace in either option order and requires a nonempty name. Both labels are case-sensitive and accept 1–128 ASCII letters, digits, `_`, `-` or `.`, excluding `.` and `..`. An empty name without an override is unnamed.

The namespace selects managed credentials, credential bindings and the default named event database. Existing `WithName` credentials keep their lookup keys. The CLI supplies its private account as the namespace and keeps its project event path. Use [WithCredentialStore](credentials.md) to inject one locked record per profile or inline ID. [WithAuthDriver](authentication.md#trusted-driver-dependency) supplies a trusted factory for a named `service.Custom` driver.

Registration that needs a credential store and startup both verify the namespace. First use writes private ownership metadata beneath the OS user config directory, even if later setup fails. Each namespace belongs to one alias and absolute Alloy home (`ALLOY_HOME`, default `~/.alloy`). A conflicting alias or home fails before store access. Keep these directories stable throughout the server lifetime. Programs running as the same user with identical settings are trusted to share that state. To isolate another project with the same alias, choose a fresh stable namespace.

## Registration and grants

```go
func (s *Server) AddAuth(name string, declaration service.Auth) error
func (s *Server) AddHTTP(name string, config service.HTTP) error
func (s *Server) AddProvider(name string, config provider.Config) error
func (s *Server) AddMCP(name string, config mcp.Config) error
func (s *Server) AddHarnessProfile(name string, profile harness.Profile) error
func (s *Server) AddClient(name string, config Client) error
```

- `AddAuth` declares an optional [shared profile](authentication.md#optional-named-sharing-and-adapter-policy). An unbound profile cannot be used for login.
- `AddHTTP`, `AddProvider` and `AddMCP` register [HTTP](service.md), [inference](providers.md) and [MCP](mcp.md) resources. Each has its own grants and capacity.
- `AddHarnessProfile` validates a [profile](harness.md) against registered dependencies. The client needs separate grants for the profile and every dependency.

Registration is closed during login and once startup begins. Registration checks configuration without contacting upstreams. A custom factory can construct a driver but must perform no setup.

### Client permissions

```go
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

`AddClient` requires a unique name and a unique token. Empty lists grant nothing. List exact subjects independently under `Publish` and `Subscribe`. Resource names use 1–128 ASCII letters, digits, dots, underscores or hyphens; standalone `.` and `..` are invalid resource names.

Each request uses its own bearer token. A scoped token selects the registered client name even if the caller supplies a different `X-Alloy-Node`. A local token selects the validated header value or defaults to `local`. These display names appear in the handshake and event producer field. Equal names across domains never share inboxes, leases or MCP sessions.

- Scoped ownership follows the registered name. Instances using that binding share work. Rotating the token at restart retains inboxes; reassigning a name gives the new client access to earlier deliveries for subjects it may subscribe to.
- Local inboxes use the validated label, so every local credential holder can select any local inbox. MCP sessions belong to the shared local domain regardless of label. A holder still needs the gateway session ID and an authorized request. Sessions end on server restart.

HTTP and provider grants are independent even for identical names. A harness profile requires grants for the profile, its provider and every referenced MCP connection. Subscribe permission covers subscription creation, claim and finish. A waiting claim caps its poll at client expiry and reauthenticates after each wait before checking for a delivery.

Tokens require 32–4096 printable non-whitespace ASCII characters; generate them randomly. The registry stores hashes, not plaintext. Expiry must be in the future if set; zero lasts until revocation/process exit. `Client.String()` and `GoString()` redact the token, which is also excluded from JSON; ordinary application configuration/logging is still sensitive.

### Revocation and connected nodes

```go
func (s *Server) RevokeClient(name string) bool
func (s *Server) ConnectedNodes() []ConnectedNode

type ConnectedNode struct {
    Name        string
    ConnectedAt time.Time
}
```

`RevokeClient` returns whether a binding existed and denies new authenticated operations, not already admitted work or existing idle handshake sessions.

`ConnectedNodes` snapshots observed live handshakes, not all SDK consumers, registered definitions, or running processes. Names are descriptive metadata.

### Same-user access

`WithAccess(SameUser())` opts into full resource access for any process that can read the private binding. Use it with a case-sensitive `WithName` of 1–63 ASCII letters, digits, hyphens or underscores, starting with a letter or digit. `Run` rejects an absent or invalid discovery name, a zero or repeated `Access` policy, a conflicting name reservation, or a configured public tunnel. `EnableTunnel` rejects a server already configured for same-user access.

At startup `Run` exclusively reserves the name in the private Alloy root (`ALLOY_HOME`, default `~/.alloy`). It generates a fresh random resource bearer and publishes a private, loopback-only binding before signaling readiness. A [node using `ServerName`](node.md#configuration-and-construction) resolves that binding without CLI configuration or explicit credentials. Recreate the node and its native clients after restart. The runtime credential and generation rotate; stable credentials and events still follow the configured storage namespace or event path.

`AddClient` bindings can coexist with same-user access and keep their own grants. A process able to read the private binding can obtain broad access independently of any scoped token it holds. See [same-user authority](../security.md#same-user-access) for the trust boundary.

## Running the server

```go
func (s *Server) Run(ctx context.Context) error
func (s *Server) Ready() <-chan struct{}
func (s *Server) Addr() string
func (s *Server) LocalGeneration() string
```

`Run` binds `127.0.0.1` on an available port and blocks until cancellation/failure. Capabilities can remain unavailable pending setup without blocking unrelated capabilities. Caller cancellation normally returns nil; startup/serving/shutdown failures are returned. An instance runs once, even after failed startup; repeat calls return `ErrAlreadyRun`.

Before binding, `Run` makes a best-effort scan for nonfatal auth warnings without renewing or contacting upstreams. The scan shares one 100 ms budget across all profiles, shortened by the `Run` context. If another instance's setup holds a credential lock, the scan stops when its budget expires and does not report a timed-out profile as unavailable. Warnings can omit profiles; use [`AuthStatus`](#explicit-authentication) with your own deadline to inspect specific resources. The scan is synchronous: [custom inspectors](authentication.md#trusted-driver-dependency) must return promptly when their context ends.

`Ready` closes after local serving is prepared and any same-user binding has been published. It stays closed after shutdown and stays open if local startup fails before that point. Tunnel startup is independent. Observe `Run`'s result/context as well. `Addr` is empty before readiness. `LocalGeneration` is empty until same-user readiness and for servers without same-user access; it returns the non-secret generation of this instance. Both retain their last values after shutdown and do not indicate liveness.

On shutdown the server withdraws its resource binding, stops serving and closes its owned resources before releasing the name. If the process exits without cleanup, discovery rejects the abandoned binding and the next successful reservation removes it. The CLI publishes a separate control record for its own live generation. Embedded servers have no CLI control listener.

## Explicit authentication

```go
func (s *Server) LoginAuth(ctx context.Context, options service.LoginOptions, selections ...string) error
func (s *Server) AuthStatus(ctx context.Context, resource string) (service.Status, error)
func (s *Server) LogoutAuth(ctx context.Context, selection string) ([]string, error)
func (s *Server) VerifyAuth(ctx context.Context, resource string) (service.VerificationResult, error)
```

**Selectors.** Use `http/<name>`, `provider/<name>` or `mcp/<name>` for a registration. Use the bare profile ID for a bound shared profile. These are Go selectors. See the [CLI syntax](../../cmd/alloy/README.md#resource-login-status-and-logout) for shell commands.

- **Inspect:** `AuthStatus` reads local state without renewal or discovery. Select an HTTP or provider resource to include that registration's cached verification result. A shared profile ID alone does not select a probe.
- **Set up:** `LoginAuth` resolves selections, deduplicates by profile and runs them sequentially in sorted order. With no selections it processes all bound declarations. Successful setup runs each configured resource check for the selected profile. Failures accumulate unless canceled. Login and logout cannot overlap.
- **Verify:** `VerifyAuth` contacts the configured GET or HEAD operation for one HTTP or provider resource. Check both the returned error and [structured result](service.md#interpret-the-result). It never starts consent.
- **Remove:** `LogoutAuth` clears local managed authority and returns the sorted IDs of affected resources. The driver may override deletion. External-only sources have no managed record. Upstream revocation is separate, and admitted requests may finish.

See [login options, states and errors](authentication.md#setup-status-and-errors) for replacement and recovery.

## Event storage and logging

```go
func (s *Server) SetEventStorePath(path string) error
func (s *Server) SetEventLogger(logger *slog.Logger, subjects ...string) error
```

`SetEventStorePath` selects a local SQLite file before `Run`; the path must be nonempty. An explicit path opens at startup and takes precedence. Choose a file the server owns; only one server can open a database at a time.

- Named servers open `alloy/servers/<sha256-of-namespace>/events.sqlite` at startup under the OS user config directory.
- Unnamed servers open `alloy/events/events.sqlite` there on first event use. They need an injected store for managed credentials.
- If the global file exists and the named file does not, selecting the namespace implicitly from `WithName` fails before readiness. Use `SetEventStorePath` to reopen a known file, or explicitly set `WithStorageNamespace` to choose isolated events. No history is copied or migrated. See [upgrade steps](../../server/README.md#choose-durable-storage).

### Legacy event recovery

```go
type LegacySubscription struct {
    Owner, Name, Subject string
}

func MigrateEventStore(ctx context.Context, path string, domains map[LegacySubscription]string) error
```

Unversioned stores with subscriptions block opening until the operator [attributes every inbox](../../server/README.md#recover-an-unversioned-event-store). Explicit paths surface the error at startup; lazy opens return HTTP 503 on event operations. Supply the exact original triples mapped to `"local"` or `"scoped"`. The function requires an existing, exclusively available unversioned database and a nonempty, complete mapping. Invalid, missing or extra entries, unknown versions and repeat migration fail. The version, subscription and delivery keys, and restart recovery of running leases commit together. A close error can follow a successful commit; check `PRAGMA user_version` before retrying. New stores and unversioned stores without subscriptions initialize automatically at version 1.

### Event logging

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
