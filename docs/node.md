# Nodes

A node is **any program participating in the Alloy intelligent system**: a script, an existing application, a watcher, code using a model, or pure code. It can connect only when it needs a capability or event exchange. It does not need to adopt an Alloy-owned main loop, handler framework, manifest, or persistent session. Future YAML-defined agent calls provide another convenient form.

Communicating nodes are central to the product: independently useful programs build on one another's work while the server supplies shared capabilities and coordination. Direct calls obtain capability results; events announce facts or coordinate asynchronous work; progress/output streams observe runs without automatically becoming durable workflow history.

## Current support and future direction

- **Implemented:** Go native HTTP/provider/MCP access, harness profile resolution, durable events, and optional handshake sessions. The CLI manages local projects and explicit foreground execution.
- **Experimental:** the TypeScript node client supports connections, profiles, and events without a handshake API or CLI-binding reader.
- **Proposed:** Python support, richer optional YAML, YAML agent-call execution, remote sessions/hosts, and multi-instance work sharing/sharding. The SDK API still needs ergonomic refinement.

The [API reference](sdk-reference/node.md) covers exact node contracts and limits; the [SDK guide](sdk.md) introduces programming concepts. Today's node transport is local: literal loopback HTTP addresses with an explicit port, plus the exact `host.docker.internal` container exception. Distributed execution remains an [architectural direction](architecture.md#distribution-and-open-decisions), not a consequence of declaring a node.

## Connect from an existing program

Construct a Go node wherever the application needs Alloy:

```go
import "alloy/node"

n, err := node.New(node.Config{
    Name:        "deployment-watcher",
    ServerURL:   "http://127.0.0.1:8080", // Use the running server's address.
    ClientToken: protectedAlloyToken,
})
if err != nil {
    return err
}
```

`New` validates configuration without connecting, installing anything, or starting a background loop. HTTP, provider, MCP, profile, and event operations use authenticated HTTP independently of `n.Run`. The application owns its requests, subscriptions, cancellation, and cleanup.

Today, self-managed programs supply explicit connection settings and an operator-provisioned Alloy credential, or use the Go same-user CLI binding described below. A display name is metadata, not authenticated identity. The Alloy credential is not an upstream provider key; the server checks its grants separately for each capability/event operation. The future connection and enrollment experience remains open.

### Use a registered HTTP API

`n.HTTP(ctx, "deployment-control")` returns an Alloy gateway base URL and authenticated native `http.Client`. Use ordinary `net/http` or a compatible SDK; upstream credentials stay on the server. HTTP grants are independent of provider/MCP permissions. See the [HTTP usage guide](../service/README.md) and [connection reference](sdk-reference/service.md#http-declaration-and-connection).

### Use a registered provider

`n.Provider(ctx, "openai")` resolves native `BaseURL()` and `Token()` settings after checking access. The helper `openai.Client(connection)` from `alloy/provider/openai` configures the native OpenAI SDK. A one-shot inference call needs neither `n.Run` nor lifecycle goroutines.

Requests still pass through Alloy, which applies upstream authentication and rechecks authorization. Connection settings retain the client's existing Alloy grants, rather than minting narrower authority. Upstream credentials stay server-side; native requests, streams, and cleanup remain application-owned. Provider compatibility does not imply Codex compatibility or permission to execute shell tools. See [provider setup](server.md#openai-login-and-the-minimal-example) and [harness composition](server.md#harness-options-compose-approved-capabilities).

Run the minimal examples in separate terminals:

```sh
go run ./examples/alpha/server
# Use the URL printed by the server, replacing PORT below.
go run ./examples/alpha/nodes/minimal-node -server http://127.0.0.1:PORT
```

Both examples read `ALLOY_CLIENT_TOKEN`; use their `.env.example` templates to configure the same protected random token. Complete the alpha server's OpenAI login first. The node makes one inference call and exits.

### Use a registered MCP connection

`n.MCP(ctx, "notes-work")` returns `URL()`, `Token()`, and `HTTPClient()` for an ordinary MCP Streamable HTTP client. Use native tools, resources, and prompts directly; there is no Alloy tool-call API. Every new HTTP exchange checks grants and expiry/revocation, including exchanges in an existing MCP session. Resolving a connection does not assert upstream readiness.

Existing harnesses can use supported gateway settings without a node handshake. Browser-origin/OAuth-only onboarding, stdio bridging, and legacy HTTP+SSE are not implemented. See [native MCP usage](../mcp/README.md) and the [gateway behavior](server.md#native-mcp-connection-gateway).

Harness profiles similarly supply composition/settings, not execution: `n.HarnessProfile(ctx, name)` resolves a recipe and checks its dependencies without launching a harness. See [harness profiles](sdk.md#harness-profiles).

## Publish and subscribe to events

A watcher can publish a request, a worker can act on it, and another node can subscribe to the result. Nodes make outbound requests to Alloy; they do not need listening ports or handshake sessions for event delivery.

With the appropriate publish grant:

```go
id, err := watcher.Publish(ctx, "dreamer.requested.v1", map[string]string{
    "source": "notion",
})
```

The worker creates a subscription and runs its handler in its own process:

```go
sub, err := dreamer.Subscribe(ctx, "worker", "dreamer.requested.v1")
if err != nil {
    return err
}

return sub.Run(ctx, func(ctx context.Context, event node.Event) error {
    // Validate event.Payload and deduplicate side effects using event.ID.
    _, err := dreamer.Publish(ctx, "dreamer.completed.v1", map[string]string{
        "request": event.ID,
    })
    return err
})
```

Create the subscription before publishing work that must wait while the consumer is offline. New subscriptions do not backfill history. The server durably stores matching deliveries, leases them to consumers, and acknowledges handler success. Delivery is at least once: handlers must tolerate duplicates, and publishing a follow-up and acknowledging its input are separate operations. JSON payload contracts and application validation remain the program's responsibility.

Different subscriptions receive their own copies. Future multi-instance communication needs explicit work sharing/sharding; today's lease-based delivery is not keyed partitioning or an ordering guarantee. See [Architecture's communication and event-delivery section](architecture.md#communication-and-event-delivery), the [delivery reference](sdk-reference/node.md#durable-events), and the [runnable event example](../examples/alpha/events.md#run-the-durable-event-demo).

### Event delivery flow

The application owns handler execution; Alloy owns durable acceptance and delivery state. Create the subscription before publishing work that must wait while a consumer is offline:

```mermaid
sequenceDiagram
    participant P as Producer program
    participant A as Alloy server / event store
    participant W as Consumer program
    W->>A: Create / reopen named subscription
    P->>A: Publish on authorized subject
    Note over A: Commit event and matching deliveries atomically
    A-->>P: Accepted event ID
    Note over A: Delivery waits even while consumer is offline
    W->>A: Poll for delivery
    A-->>W: Event with bounded lease
    Note over W: Validate payload and run application handler
    opt Publish a follow-up
        W->>A: Publish result with lineage
        A-->>W: Accepted result ID
    end
    W->>A: Acknowledge success / report failure / release
    Note over A,W: Lost acknowledgments or expired leases can redeliver
```

Polling does not start a node process or require `Node.Run`. Handlers run serially within a subscription object and should honor their cancellation/deadline; the SDK cannot forcibly stop code that ignores it. Keep subscription names stable when reopening an inbox. The publish receipt is not a completion result, and follow-up publication is not part of the input acknowledgment transaction. See [exact API, lease, and retry behavior](sdk-reference/node.md#durable-events) and [server storage](server.md#event-coordination-and-storage).

### TypeScript usage

The experimental TypeScript API follows the same connection/event model. This excerpt assumes an existing application supplies protected settings and a trusted transport; `signal` belongs to that application's lifecycle:

```ts
import { AlloyNode } from "@alloy/sdk";

const node = new AlloyNode({
  name: "research-worker",
  serverURL,
  clientToken: protectedAlloyToken,
  fetch: trustedFetch,
});

const inbox = await node.subscribe("research", "research.requested.v1", {
  signal,
});
await inbox.run(
  async (event, context) => {
    // Validate event.payload and perform the application's work.
    await context.publish("research.completed.v1", { request: event.id });
  },
  { signal },
);
```

`context.publish` carries lineage to follow-ups. The core performs no implicit filesystem/environment discovery and has no CLI-binding reader. The package is unpublished; the local package identifier is not an npm availability claim. See [TypeScript setup and transport requirements](../sdk/typescript/README.md).

### Future Python sketch

**Illustrative only: there is no Python SDK today, and these names/signatures are not a settled API.** A small async client should fit into an existing application's lifecycle rather than require a new application framework:

```python
# Proposed API, not runnable with the current repository.
async def receive_work(alloy_node):
    inbox = await alloy_node.subscribe("research", "research.requested.v1")

    async def handle(event, context):
        # Validate the payload and perform ordinary Python work.
        await context.publish("research.completed.v1", {"request": event.id})

    await inbox.run(handle)
```

Optional wrappers/decorators could simplify registration later. Go, TypeScript, Python, and other clients should share delivery semantics without forcing identical language APIs or classes.

## Lifecycle and execution ownership

Programs may own their lifecycle or let the Alloy CLI manage execution, like other executables. Neither choice changes what counts as a node. Existing applications can start subscriptions alongside their other work and stop them through normal cancellation.

Today the CLI supports explicit foreground launch and process tracking. Automatic activation, background supervision, and restart policies remain future work, not requirements for self-managed programs. Users prepare dependencies using normal Go, JavaScript, Python, or other language tooling; registration never installs dependencies or executes source. Embedded Go code shares its host application's build and privileges, not an isolation boundary.

A durable subscription can accumulate deliveries while its consumer is offline, but queued work does not launch a process. The application or operator must start the consumer. Independently hosted applications retain their own deployment, runtime dependencies, and supervision; a server connection does not prepare that environment or relocate its files.

### Implemented first slice: standalone Go node

The Go SDK also offers an **optional handshake-only session**:

```go
return n.Run(ctx)
```

`Run` connects over an internal WebSocket and waits for cancellation/disconnection. Each node instance runs once, with no automatic reconnect. Caller cancellation stops normally; connection/handshake failures and server disconnection return errors. `Ready()` closes after a successful handshake, stays closed after disconnection, and does not close on startup failure; waiters must also observe the run result or context.

The session carries neither events nor resource operations. Without `ClientToken` it is anonymous and handshake-only; handshake success grants no capability access and does not prove server identity. Redirects, environment proxies, and browser-origin sessions are unsupported. This API is not a mandatory main loop for every node.

## CLI-managed local projects

### Same-user server access

Go programs can use `node.New(node.Config{Name: "worker", ServerName: "teralith"})` to read the same user's private CLI runtime binding; do not also supply `ServerURL` or `ClientToken`. This grants full access to that CLI server's configured resources and event subjects. Existing node objects must be recreated after a server restart. Explicit scoped bindings remain the SDK default. See [CLI authority](cli.md#same-user-authority-and-local-nodes).

### Project metadata and registration

`alloy node create [path]` scaffolds a project without a server binding. With no path it suggests a name under `<ALLOY_HOME>/nodes/<name>`; custom names are supported. `alloy <server> node add <path>` records an explicit attachment, and one project may attach to several servers. The private project index makes unattached projects discoverable without scanning filesystems.

Today's optional `node.yaml` contains only a name and launch arguments:

```yaml
name: research-worker
run:
  command: [python, main.py]
```

This launches an ordinary Python program; it does not imply an implemented Python Alloy SDK. `node.LoadDefinition(path)` validates metadata without connecting or executing code. The current schema contains no server or credentials.

`alloy node run <name|path>` selects a unique project binding or the sole configured server for an unattached project, without registering it. Ambiguity requires selection or `--server`. The CLI supplies `ALLOY_SERVER_NAME`; generated Go programs also accept `-server`. This does not add automatic discovery to SDK programs launched elsewhere.

Registration records metadata, not grants or process ownership. Inspection distinguishes definitions, tracked processes, and observed handshake sessions: a process can use capabilities/events without a session, and process tracking proves neither connectivity nor upstream readiness. Removing registration leaves source and processes untouched. See [project commands](cli.md#local-node-projects-and-yaml-definitions) and [foreground execution](cli.md#foreground-node-execution).

## Proposed optional node declarations

A simple script or existing project should also be able to describe what it needs in optional YAML, without moving its implementation or lifecycle into that file. For example, **this richer schema is illustrative and not accepted today**:

```yaml
name: research-worker
run:
  command: [python, main.py]
needs:
  providers: [openai]
  mcp: [notes-work]
events:
  subscribe: [research.requested.v1]
  publish: [research.completed.v1]
```

Declarations describe requests; server policy grants access. YAML alone must not grant permissions, start the program, or retroactively queue events. Ordinary SDK programs remain free to omit it.

### Connection and identity questions

These remain open for the future declaration/SDK design, rather than extending today's CLI binding rules by assumption:

- Whether a server URL belongs in YAML, a separate local binding, environment/options, or another connection mechanism; precedence and portability need design.
- How a self-managed program selects and authenticates to a server, obtains its Alloy identity, and reconnects without depending on CLI-owned startup.
- How reusable node definitions relate to installations, running instances, and durable inbox ownership, especially when several instances share work.
- How YAML requirements and code configuration compose without duplicate or conflicting declarations. Secret values must remain outside portable YAML.

### Proposed YAML agent-call nodes

An additional future form is a standalone agent call using a harness profile, without handwritten launcher code:

```yaml
name: research
agent:
  profile: research-default
  prompt: Summarize the supplied research question.
```

Exact keys and input binding remain proposed. An explicit model overrides the profile's model default; omitting it uses that default. Behavior when neither supplies a model remains open. This form is not supported by today's loader/CLI, and resolving a profile does not launch a harness.

Use progressive disclosure: start with a profile and task, then expose model overrides, skills, sessions, and native harness options as needed. Local or remote execution needs explicit placement; a profile reference does not relocate work or make the caller's files available remotely. See [callable agents](server.md#callable-agent-execution).

## SDK ergonomics still to refine

The implemented API is a working foundation, not a finished authoring experience. Refine connection setup, identity/binding, cancellation, subscription ownership, and optional function wrappers against both small scripts and existing applications. Preserve native resource clients and shared event semantics while keeping each language idiomatic.

### Proposed `Send` and `OnReceive`

These are possible convenience names, not a decided rename: `Send` could publish to a subject, and `OnReceive` could open a durable inbox and run a handler. Keep separate subscription creation available so durable receipt can be established before a consumer runs. Current Go APIs remain `Publish`, `Subscribe`, and `Subscription.Run`; Python/wrapper sketches are not commitments to matching signatures.

### Proposed agent-invoked event tools

Today application code subscribes, invokes handlers, and publishes results. A future harness integration could let an agent publish/receive authorized events as tools. Tool shape, durable inbox ownership, acknowledgments, and agent policy still need design; exposing a tool must not silently change delivery semantics. Payload discovery and schema support remain [future messaging work](architecture.md#proposed-event-schemas-and-streams).
