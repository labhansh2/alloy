# Go node

Import `alloy/node`. Create a node once, then [resolve connections](#native-connection-resolution) or [exchange durable events](#durable-events). Both work without calling `Run`. Only [handshake sessions](#optional-handshake-session) use that method. Do not copy a `Node` or `Subscription` after construction.

## Configuration and construction

```go
type Config struct {
    ServerName  string
    Name        string
    ServerURL   string
    ClientToken string
}
func New(config Config) (*Node, error)
```

`New` validates settings without starting processes/connections. `Name` identifies the program in diagnostics. Use 1–128 ASCII letters, digits, dots, underscores or hyphens. The server authorizes the credential. Choose one binding mode:

- `ServerURL` and an Alloy `ClientToken`: URL must be HTTP with a literal loopback IP and explicit port, or exact `host.docker.internal`; no userinfo, non-root path, query, or fragment. An empty token permits only an anonymous handshake, not capability/events access.
- `ServerName`: reads the same user's private resource binding under `ALLOY_HOME` (default `~/.alloy`), independently of CLI projects and `locations.json`. Use 1–63 ASCII letters, digits, hyphens or underscores, starting with a letter or digit. Names are case-sensitive; CLI creation has additional reservations. Must not be combined with URL/token. Discovery requires a live publication with an HTTP loopback IP and nonzero port; `host.docker.internal` is available only through explicit configuration. Lookup checks local files and locks without contacting the endpoint. Failure returns an error without trying another binding. The snapshot grants full local authority; recreate the node and native clients after restart. See [discovery filesystem requirements](../security.md#same-user-access).

`Config`/`Node` `String()` and `GoString()` redact credentials; `ClientToken` is excluded from config JSON. Do not infer that unrelated application logs are safe.

## Native connection resolution

```go
func (n *Node) HTTP(ctx context.Context, name string) (service.Connection, error)
func (n *Node) Provider(ctx context.Context, name string) (provider.Connection, error)
func (n *Node) MCP(ctx context.Context, name string) (mcp.Connection, error)
func (n *Node) PublicMCP(ctx context.Context, name string) (mcp.Connection, error)
func (n *Node) HarnessProfile(ctx context.Context, name string) (harness.Connection, error)
```

These perform independent authenticated access checks without `Run`, using a five-second HTTP timeout, rejected redirects, and no environment proxy. They do not probe upstream readiness or mint narrower credentials; settings retain the existing Alloy token/grants. Each subsequent gateway exchange rechecks access.

- [HTTP](service.md#node-connection): use the returned base URL and authenticated HTTP client.
- [Provider](providers.md#connection): pass the connection to a vendor helper or configure the native SDK with the Alloy endpoint and token.
- [MCP](mcp.md#connection): `MCP` returns local settings. `PublicMCP` discovers the ready HTTPS tunnel endpoint under the same grant. Open a session separately.
- [HarnessProfile](harness.md#resolved-connection): checks the profile and all provider/MCP dependencies. The caller owns process and workspace setup.

### Access errors

Each method validates the resource name and requires a nonempty client token before contacting the server; those two failures occur without sending a request.

```go
type AccessError struct {
    StatusCode int // HTTP status returned by the rejected access check
}
func (e *AccessError) Error() string
```

- A server rejection returns `*node.AccessError`. Match it with `errors.As` to read `StatusCode`. Every unexpected status is a rejection, including a denial (for example 401 or 403), a redirect (3xx is never followed), and an unexpected success status: HTTP, provider and MCP access checks expect 204, while `HarnessProfile` expects 200. A public MCP endpoint must still be a valid HTTPS URL with no userinfo, query, or fragment, and a harness profile body must still be a valid profile within 64 KiB; response parsing failures are separate errors.
- Cancellation and caller deadlines wrap `ctx.Err()`: match them with `errors.Is(err, context.Canceled)` or `errors.Is(err, context.DeadlineExceeded)`. The five-second access limit is independent of the caller context; exceeding it returns an access request failure, not a context error.
- Transport failures return an access request failure that is neither an `*AccessError` nor a wrapped context error.
- Error messages contain only the resource label and status. Response bodies, tokens, and server details are omitted, so errors are safe to log.

Compatibility: rejection messages keep the printable form `<resource> access rejected (HTTP <status>)`, so existing substring checks such as `403` still match; prefer `errors.As` on `*AccessError`. New code should not depend on the resource label text. Previously, redirects and caller cancellation produced generic string errors for some methods; they are now observable through `errors.As` and `errors.Is` as described above.

## Durable events

```go
type Event struct {
    ID            string
    Subject       string
    Producer      string
    CorrelationID string
    CausationID   string
    PublishedAt   time.Time
    Payload       json.RawMessage
}
type EventHandler func(context.Context, Event) error

func (n *Node) Publish(ctx context.Context, subject string, payload any) (string, error)
func (n *Node) Subscribe(ctx context.Context, name, subject string) (*Subscription, error)
func (s *Subscription) Run(ctx context.Context, handler EventHandler) error
```

### Publishing and subscribing

- `Publish` encodes JSON (maximum 512 KiB), returning an ID after durable commit even with no subscribers. An ambiguous request failure may occur after commit; there is no implicit replay. Publishing on the same node with its handler context propagates correlation/causation.
- `Subscribe` creates/reopens an exact-subject inbox owned by the authenticated client. A stable name cannot be rebound to another subject. Holding future deliveries starts on creation, including while offline; earlier history is not backfilled. Distinct subscription names create fan-out, not a worker pool.
- `Run` invokes a nonnil handler serially. Only one invocation may run on a subscription object at once; it may run again after stopping. Success acknowledges; an error/panic fails without sending its private contents to the broker. Caller cancellation releases the lease and normally returns nil; transport/auth errors return to the application, which owns supervision/reconnection.

### Leases, retries and cancellation

- The server allows one active five-minute lease per subscription. Handler context expires two seconds before lease expiry; honor it, because the SDK cannot forcibly stop arbitrary code. No lease heartbeat is provided. Outcome reporting uses independently bounded cleanup of at most three seconds and remaining lease time.
- Failed attempts retry after one second, then two seconds; the third failure is retained. Lost/expired leases can redeliver, including after server restart. Delivery is at least once, without ordering or exactly-once guarantees. Follow-up publication and input acknowledgment are not atomic.

Event HTTP requests have a fifteen-second timeout around ten-second long polling. Payload validation/idempotent side effects are application-owned. For scoped clients the producer uses the registered name; for [same-user access](server.md#same-user-access) it uses the validated node label. See [storage mechanics](../server.md#event-coordination-and-storage).

## Optional handshake session

```go
func (n *Node) Run(ctx context.Context) error
func (n *Node) Ready() <-chan struct{}
```

`Run` opens an outbound internal WebSocket handshake/session and waits. Caller cancellation is a normal stop; connection/handshake/unexpected disconnect failures return errors. There is no reconnect; each node instance runs once, with repeat calls returning `ErrAlreadyRun`.

`Ready` closes after successful handshake, stays closed after disconnect, and remains open on startup failure. Observe `Run`/context as well. It neither proves server identity nor grants capability access. Sessions carry no events or application handlers; see [lifecycle](../node.md#lifecycle-and-execution-ownership).

## Portable project metadata

```go
type Definition struct {
    Name string
    Run  *RunDefinition
}
type RunDefinition struct {
    Command []string
}
func LoadDefinition(path string) (Definition, error)
```

Reads a single YAML document from a regular file up to 16 KiB: only `name` and optional `run.command` are accepted. Unknown fields, including server bindings, fail validation. Supply a nonempty argument list of strings without NUL bytes and a nonblank executable name. There is no implicit shell. Loading metadata neither connects nor grants access/executes code; CLI launch is separate. Ordinary programs need no manifest.
