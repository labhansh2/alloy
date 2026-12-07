# Package `node`

Import `alloy/node`. An ordinary Go program can use capability/event operations independently of the optional handshake session. Methods are concurrent-safe; do not copy `Node` or `Subscription` values. See [Nodes](../node.md) for usage and future declaration proposals.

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

`New` validates settings without starting processes/connections. `Name` is metadata, not authenticated identity. Choose one binding mode:

- `ServerURL` and an Alloy `ClientToken`: URL must be HTTP with a literal loopback IP and explicit port, or exact `host.docker.internal`; no userinfo, non-root path, query, or fragment. An empty token permits only an anonymous handshake, not capability/events access.
- `ServerName`: reads the same user's CLI-managed runtime binding. Must not be combined with URL/token. This is full local same-user authority, not remote enrollment; recreate node objects after server restart.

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

`HTTP` returns native HTTP settings under its own grant, separately from provider/MCP permissions. `MCP` returns local settings; `PublicMCP` discovers the tunnel's ready HTTPS endpoint under the same grant. Neither initializes an MCP session. `HarnessProfile` checks the profile and all provider/MCP dependencies, returning configuration/native settings without launching a harness, workspace, or session. See [HTTP](service.md#http-declaration-and-connection), [provider](providers.md#connection), [MCP](mcp.md#connection), and [harness](harness.md) value contracts.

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

- `Publish` encodes JSON (maximum 512 KiB), returning an ID after durable commit even with no subscribers. An ambiguous request failure may occur after commit; there is no implicit replay. Publishing on the same node with its handler context propagates correlation/causation.
- `Subscribe` creates/reopens an exact-subject inbox owned by the authenticated client. A stable name cannot be rebound to another subject. Holding future deliveries starts on creation, including while offline; earlier history is not backfilled. Distinct subscription names create fan-out, not a worker pool.
- `Run` invokes a nonnil handler serially. Only one invocation may run on a subscription object at once; it may run again after stopping. Success acknowledges; an error/panic fails without sending its private contents to the broker. Caller cancellation releases the lease and normally returns nil; transport/auth errors return to the application, which owns supervision/reconnection.
- The server allows one active five-minute lease per subscription. Handler context expires two seconds before lease expiry; honor it, because the SDK cannot forcibly stop arbitrary code. No lease heartbeat is provided. Outcome reporting uses independently bounded cleanup of at most three seconds and remaining lease time.
- Failed attempts retry after one second, then two seconds; the third failure is retained. Lost/expired leases can redeliver, including after server restart. Delivery is at least once, without ordering or exactly-once guarantees. Follow-up publication and input acknowledgment are not atomic.

Event HTTP requests have a fifteen-second timeout around ten-second long polling. Payload validation/idempotent side effects are application-owned. Producer identity comes from the authenticated binding, with the documented same-user CLI exception. See [storage mechanics](../server.md#event-coordination-and-storage).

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

Reads bounded, single-document YAML from a regular file: only `name` and optional `run.command` are accepted. Unknown fields, including server bindings, fail validation. Commands are argument vectors without an implicit shell. Loading metadata neither connects nor grants access/executes code; CLI launch is separate. Ordinary programs need no manifest. Richer needs/agent YAML remains proposed, not accepted by this loader.
