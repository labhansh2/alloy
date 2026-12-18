# Nodes

A node is a program that uses an Alloy capability or exchanges events. A script that runs once, a watcher and a continuously running worker can all participate in the same system. This lets users [turn repeated work into reusable capabilities](vision.md#what-grows-with-you) without committing every program to a common runtime.

## Identity and access

There are three independent facts about a local program:

- **Its name** identifies it in diagnostics. A project definition can supply that name and a launch command.
- **Its binding** identifies the server and supplies an Alloy credential. The server authorizes operations through that credential. Two processes with different names can share the same authority.
- **Its execution state** records whether an application or the CLI has started a process. A registered project may be stopped, and an unregistered process may use the SDK.

An explicit client binding can carry scoped grants. A same-user CLI binding instead trusts the OS user with the server's full local authority. The CLI rotates the runtime credential at restart, so previously constructed nodes need a fresh binding. See [access modes](security.md#current-access-modes).

## Connection resolution

A node makes an authenticated control request for a named resource. The server checks the grant and returns native settings pointing to Alloy. This operation can succeed while the upstream is offline or awaiting setup. The first native exchange is a separate request through the [gateway](server.md#shared-http-gateway).

This separation keeps upstream credentials on the server while the application retains control of the native client. A client can stream inference or maintain an MCP session without holding a separate Alloy session open. Resolved settings retain the original client's grants, so handing them to another process also shares that authority.

## Publish and subscribe to events

A watcher, a worker and a briefing program can run on independent schedules. A subscription establishes a durable inbox before work arrives. The consumer initiates delivery by polling, so programs can operate without inbound network listeners. Only the producer and server need to be online at publication time.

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

The CLI can launch a local command in the foreground and track its process. The optional Go handshake uses a separate WebSocket to record a connected session. A session carries neither capability calls nor events. An anonymous handshake is possible, so a session alone proves neither application health nor authority. Removing a registration leaves source files and running processes untouched.

For practical setup see [Go nodes](../node/README.md), [TypeScript nodes](../sdk/typescript/README.md) and [local projects](../cmd/alloy/README.md#local-node-projects-and-yaml-definitions). Automatic activation and remote execution are [proposals](plans/programs.md).
