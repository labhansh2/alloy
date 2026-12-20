# Nodes

A node is a program that uses an Alloy capability or exchanges events. A script that runs once, a watcher and a continuously running worker can all participate in the same system. This lets users [turn repeated work into reusable capabilities](vision.md#what-grows-with-you) without committing every program to a common runtime.

## From a script to a worker

Imagine a script that reads a research question from a file and asks a model for a summary. Its first version runs whenever you invoke it. It needs a provider connection for the duration of one call. There is no need to register a project, keep a socket open or hand control of the script to Alloy.

Later, a watcher could submit questions whenever a document changes. The same summarization function can run inside a subscription handler. Now there is a reason to keep the process running: it is waiting for work. A separate program can subscribe to the summaries and build a daily briefing without knowing how the questions were collected.

Go and experimental TypeScript nodes both support general HTTP services, inference providers, MCP, harness profiles and durable events. TypeScript uses a caller-supplied `fetch` and an explicit endpoint and token. Named same-user discovery and persistent handshake sessions are Go features. See [the SDK guide](sdk.md) for how each client connects and [the event flow](#event-delivery-flow) for what survives downtime.

## Identity and access

There are three independent facts about a local program:

- **Its name** identifies it in diagnostics. A project definition can supply that name and a launch command.
- **Its binding** identifies the server and supplies an Alloy credential. The server authorizes operations through that credential. Two processes with different names can share the same authority.
- **Its execution state** records whether an application or the CLI has started a process. A registered project may be stopped, and an unregistered process may use the SDK.

Use an explicit URL and token for a scoped client. For a trusted Go program, supply `ServerName` to discover a server that opted into same-user access. Lookup reads a protected binding in the same Alloy home, without contacting the server or consulting CLI project registration. The binding grants full local resource authority; an isolated worker must have no access to it. Recreate the node and any resolved native clients after a server restart. A failed name lookup or an explicit credential rejection does not fall back to another binding. See [access modes](security.md#current-access-modes).

## Connection resolution

A node makes an authenticated control request for a named resource. The server checks the grant and returns native settings pointing to Alloy. This operation can succeed while the upstream is offline or awaiting setup. The first native exchange is a separate request through the [gateway](server.md#shared-http-gateway).

This separation keeps upstream credentials on the server while the application retains control of the native client. A client can stream inference or maintain an MCP session without holding a separate Alloy session open. Resolved settings retain the original client's grants, so handing them to another process also shares that authority.

For example, an event worker can resolve an `inventory` HTTP service with Go's `n.HTTP(ctx, "inventory")` or [TypeScript's `node.http("inventory", { signal })`](../sdk/typescript/README.md#general-http-services), fetch a record under the returned gateway URL and publish a result linked to the job. Switching to a second inventory service changes server registration, the HTTP grant and the name supplied to the worker. The worker's HTTP call stays the same.

## Publish and subscribe to events

A watcher, a worker and a briefing program can run on independent schedules. A subscription establishes a durable inbox before work arrives. The consumer initiates delivery by polling, so programs can operate without inbound network listeners. Only the producer and server need to be online at publication time.

### A research inbox

In Go, the worker opens an inbox with a stable name and an exact subject. Create it before the watcher publishes its first request. The server retains future deliveries for that inbox even when the worker is offline. It does not backfill earlier requests.

```go
inbox, err := worker.Subscribe(ctx, "summaries", "research.requested.v1")
if err != nil {
    return err
}
return inbox.Run(ctx, func(ctx context.Context, event node.Event) error {
    summary, err := summarize(ctx, event.Payload)
    if err != nil {
        return err
    }
    _, err = worker.Publish(ctx, "research.completed.v1", map[string]string{
        "request": event.ID,
        "summary": summary,
    })
    return err
})
```

Here `summarize` is application code. It validates the request and calls the selected model. The worker's client needs permission to subscribe to `research.requested.v1` and publish to `research.completed.v1`. The watcher needs its own publish grant. A briefing program would open a separate inbox on the completion subject.

For a scoped worker, the registered client owns its inbox regardless of the node's display name. In same-user mode, reuse the same node name to reopen its inbox. Those namespaces are separate, so a local worker with the same display name as a scoped client does not inherit that client's inbox. Returning `nil` acknowledges the request. Returning an error reports a failed attempt. The same node and handler context carry the request's lineage into the completion event, which makes it possible to trace a summary back to the question that produced it.

### Event delivery flow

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

The consumer executes handlers serially within a subscription object. Cancellation signals the handler, but the application must cooperate. If a worker completes a side effect and loses the acknowledgment, the server can deliver the input again. A follow-up carries lineage so programs can trace a result to its input. That link does not make publishing and acknowledgment atomic. See [delivery guarantees](sdk-reference/node.md#durable-events) and [server storage](server.md#event-coordination-and-storage).

## Lifecycle and execution ownership

A durable inbox can accumulate work while its consumer is offline. Neither the arrival of work nor a project registration starts the consumer. The application or its operator owns startup, dependencies, supervision and cleanup.

The CLI can launch a local command in the foreground and track its process. The optional Go handshake uses a separate WebSocket to record a connected session. A session carries neither capability calls nor events. An anonymous handshake is possible, so a session alone proves neither application health nor authority. Embedded servers can read live handshakes with `ConnectedNodes`; the application owns any decisions based on those observations. Removing a registration leaves source files and running processes untouched.

For practical setup see [Go nodes](../node/README.md), [TypeScript nodes](../sdk/typescript/README.md) and [local projects](../cmd/alloy/README.md#local-node-projects-and-yaml-definitions).

### Local project metadata

A CLI-managed project can describe how to start an existing program in `node.yaml`:

```yaml
name: research-worker
run:
  command: [python, main.py]
```

The [loader](sdk-reference/node.md#portable-project-metadata) accepts a name and an optional command. The CLI needs the command for foreground execution. This example starts a Python program with the user's installed interpreter; Alloy does not install dependencies or provide a Python SDK. The server binding lives outside the file.

## Proposed optional node declarations

A simple script or existing project should also be able to describe what it needs in optional YAML, without moving its implementation or lifecycle into that file. For example, **this richer schema is illustrative and not accepted today**:

```yaml
name: research-worker
run:
  command: [python, main.py]
needs:
  providers: [writer]
  mcp: [notes]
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
  profile: review
  prompt: Summarize the supplied research question.
```

Exact keys and input binding remain proposed. In this proposal an explicit model would override the profile's model default; omitting it would use that default. Behavior when neither supplies a model remains open. This form is not supported by today's loader/CLI, and resolving a profile does not launch a harness.

Use progressive disclosure: start with a profile and task, then expose model overrides, skills, sessions, and native harness options as needed. Local or remote execution needs explicit placement; a profile reference does not relocate work or make the caller's files available remotely. See [callable agents](server.md#callable-agent-execution).

### Proposed agent-invoked event tools

Today application code subscribes, invokes handlers, and publishes results. A future harness integration could let an agent publish/receive authorized events as tools. Tool shape, durable inbox ownership, acknowledgments, and agent policy still need design; exposing a tool must not silently change delivery semantics. Payload discovery and schema support remain [future messaging work](architecture.md#proposed-event-schemas-and-streams).
