# Nodes

## SDK and broader design

A node is **an ordinary, reusable, connectable program**. A registered set of handlers with an optional lifecycle is a useful authoring style, not the definition of every node. Preserve the plain-function examples below while leaving exact APIs, required metadata, and execution modes open.

**Status: standalone Go nodes have connection settings, optional handshake sessions, and durable event delivery.** Existing applications, watchers, connectors, agents, and future user-built frontends should be able to participate without turning every internal function into an Alloy handler. The [vision](vision.md) takes precedence where earlier sketches prescribe a mandatory manifest, runner, or SDK-owned main loop.

See the [current SDK specification](sdk.md) for consolidated implemented contracts, limits, and native-client compatibility. Future enrollment/helper proposals do not change the current loopback-only transport.

## Implemented first slice: standalone Go node

```go
import "alloy/node"

n, err := node.New(node.Config{
    Name:      "deployment-watcher",
    ServerURL: "http://127.0.0.1:8080", // Use the running server's address.
    // ClientToken: protectedAlloyToken, // Optional for handshake; required for authorized resources and events.
})
if err != nil {
    return err
}

return n.Run(ctx)
```

`New` validates configuration without connecting or installing anything. `Run(ctx)` makes an outbound connection, completes a versioned handshake, and waits until cancellation or disconnection. Canceling the caller's context stops normally; connection/handshake failures and server disconnection return errors. Each instance runs once, with no automatic reconnect. `Ready()` closes after a successful handshake, remains closed after disconnection, and never closes on startup failure; callers waiting on it must also observe the run result or their context.

The current session transport is an internal WebSocket connection, not part of the public authoring API. Nodes do not open a listening port. This slice supports HTTP URLs with a literal loopback IP and explicit port, plus the exact `host.docker.internal` alias for containers reaching their host's loopback server. Other remote hosts are rejected; redirects, proxies from environment configuration, and browser-origin sessions are unsupported. An optional `ClientToken` authenticates the connection; without it, the session is anonymous and handshake-only. A supplied name is descriptive metadata, not identity. Handshake success does not prove server identity or grant provider access. The handshake does not carry events; the event SDK uses separate HTTP requests.

## CLI-managed local projects

### Same-user server access

Local programs can connect to a CLI-managed server without manual client registration using `node.New(node.Config{Name: "worker", ServerName: "teralith"})`. This reads the same user's private runtime binding; do not also set `ServerURL` or `ClientToken`. Such nodes have full access to that server's configured resources and event subjects. Use distinct stable node names for independent event inboxes. Existing node instances must be recreated after a server restart. Explicit scoped bindings remain the SDK default. See [CLI authority and lifecycle](cli.md#same-user-authority-and-local-nodes).

### Project metadata and registration

Use `alloy node create [path]` to scaffold a project without a server. With no path it suggests a metal name and creates `<ALLOY_HOME>/nodes/<name>`; custom names are equally supported. The private local project index makes unattached projects visible in `alloy node list` without filesystem scanning. Explicit server registration is `alloy <server> node add <path>`; one project can register with several servers.

Project-local `node.yaml` contains `name` and optional `run.command` launch arguments; `node.LoadDefinition(path)` validates it without connecting or executing code. Definitions contain no server or credentials. `alloy node run <name|path>` selects a unique project binding or, for an unattached project, the sole configured server **without registering**. Ambiguity requires selection or `--server`. The selected binding is supplied in `ALLOY_SERVER_NAME`; generated programs also accept `-server` and have no fixed server default. This CLI selection does not add implicit server discovery to `node.New` outside the CLI.

Registration records metadata, not grants or process ownership. Global `node list` shows attachments and each running instance's selected server. Server-local views separately show definitions, tracked CLI-run processes, and observed same-name handshakes. An event/provider consumer can show a running process without calling `Node.Run`; a missing session does not mean "offline." Process tracking proves neither SDK connectivity nor upstream readiness. `node remove <name>` leaves source and processes untouched, and its local project entry remains discoverable. Ordinary SDK applications remain free to omit manifests. See [node project commands and YAML schema](cli.md#local-node-projects-and-yaml-definitions) and [foreground execution](cli.md#foreground-node-execution).

### Use a registered MCP connection

With an explicit `server.Client.MCP` grant, `n.MCP(ctx, "notes-work")` checks access independently of `n.Run` and returns `connection.URL()`, `Token()`, and `HTTPClient()` for an ordinary MCP Streamable HTTP client. Use native tools, resources, prompts, and supported protocol features directly; there is no Alloy tool-call API. The token retains the client's grants and is not the upstream credential. Every new HTTP exchange checks expiry/revocation, including those in an existing MCP session. Access approval does not assert upstream readiness.

Existing harnesses and agent UIs can use the gateway URL and Alloy bearer token through their own configuration without an Alloy node session. Browser-origin and OAuth-only onboarding, stdio bridging, and legacy HTTP+SSE are not implemented. See [native usage](../mcp/README.md) and [transport, session, and limit contracts](sdk.md#native-mcp-connection-gateway).

### Use a registered provider

With a server-approved `ClientToken`, `n.Provider(ctx, "openai")` checks access and returns native client settings: `connection.BaseURL()` and `connection.Token()`. Feed these into a compatible native SDK or HTTP client; the upstream key stays on the server. This access check is a separate authenticated HTTP request and does not require `Run`. Every subsequent gateway request rechecks authorization, so a previously obtained connection does not bypass revocation. The settings retain the client's existing grants, rather than minting a narrower token.

For OpenAI, `client := openai.Client(connection)` from `alloy/provider/openai` returns the native SDK configured with the Alloy connection. A one-shot request needs neither `n.Run` nor lifecycle/transport goroutines. See [provider setup and login](server.md#openai-login-and-the-minimal-example). The connection itself has no background lifecycle; callers own native requests, streams, and cleanup. Anonymous nodes cannot obtain provider access. Browser/OAuth login happens only on the server; upstream credentials never need to be copied to the node.

Run the examples in separate terminals:

```sh
go run ./examples/alpha/server
# Use the URL printed by the server, replacing PORT below.
go run ./examples/alpha/nodes/minimal-node -server http://127.0.0.1:PORT
```

The alpha server registers OpenAI, so complete its login setup first. Both alpha examples read `ALLOY_CLIENT_TOKEN` from their environment; use their `.env.example` templates to configure the same protected random token on each side. The alpha node makes one inference call and exits; the long-lived session API above remains available to other programs. A bare `server.New()` in other programs still needs no provider or account.

Provider access is native-compatible access **through the server**, not a direct connection to the upstream. Request/response content traverses the gateway. A native inference SDK helper does not establish Codex SDK compatibility or authorize local shell/filesystem tools; see [current harness limitations](sdk.md#harness-configuration-and-support-proposal).

### Future richer declarations

The SDK node is the running participant. Today's optional `node.yaml` contains its name and optional launch arguments, not server bindings or permission grants. A future declaration could supply requested capabilities or subscriptions. Code supplies behavior and handlers; declarations request access, while server policy grants it. How richer declarations interact with code and server policy remains open. **The current SDK does not require YAML.**

### Dependencies and execution ownership

For now, users prepare dependencies and launch each node with their normal tools: Go modules/builds, npm or pnpm, uv or a manually managed virtual environment, as appropriate. Go and the experimental [TypeScript HTTP node client](../sdk/typescript/README.md) exist today; richer cross-language declarations below remain proposals. Alloy supplies connectivity, not implicit package installation, shared virtual environments, or inherited server credentials. Node and server placement on the same machine does not change that boundary. Deliberately embedded Go nodes would instead share the server's build dependencies and privileges.

The CLI can explicitly launch a declared command in the foreground. Environment preparation and supervision remain future work, not requirements for a self-managed node. Registration never installs or executes projects.

## Publish and subscribe to events

Events let independently running nodes communicate through Alloy. A watcher can publish a request, a plain Go worker can act on it, and another node can subscribe to the result. The node makes outbound requests to Alloy; it does not need a listening port.

With publish permission for `dreamer.requested.v1`, a watcher can send:

```go
id, err := watcher.Publish(ctx, "dreamer.requested.v1", map[string]string{
    "source": "notion",
})
```

In the worker application, the authenticated node subscribes to requests and can publish results if granted that subject:

```go
sub, err := dreamer.Subscribe(ctx, "worker", "dreamer.requested.v1")
if err != nil {
    return err
}

return sub.Run(ctx, func(ctx context.Context, event node.Event) error {
    // Use event.Payload, and use event.ID to deduplicate side effects.
    _, err := dreamer.Publish(ctx, "dreamer.completed.v1", map[string]string{
        "request": event.ID,
    })
    return err
})
```

Start the subscription once before publishing requests that must reach it. Alloy retains subsequent requests while the worker is offline and acknowledges only after the worker reports success. A node that's part of another application keeps that application's lifecycle. Payloads use JSON; use a shared Go type or a documented payload contract and a versioned subject. Neither node needs the handshake-only `n.Run`.

See [SDK delivery semantics and grants](sdk.md#durable-events-between-go-nodes) and the [runnable alpha example](../examples/alpha/events.md#run-the-durable-event-demo). TypeScript nodes use `publish`, `subscribe` and `subscription.run`; an explicit handler `context.publish` carries lineage to follow-ups. Their runtime-neutral core requires a trusted fetch transport and does not start a handshake session or read CLI-managed bindings. See the [TypeScript usage and transport boundaries](../sdk/typescript/README.md).

### Proposed `Send` and `OnReceive`

One possible authoring API is `n.Send(ctx, subject, payload)` and `n.OnReceive(ctx, name, subject, handler)`. `Send` addresses a subject, which can have zero or more recipients. `OnReceive` could create or reopen a named durable inbox and run its handler in one call. Keep separate registration available for apps that want to establish durable receipt before the handler starts. These names and the combined operation are proposals; the current methods are `Publish`, `Subscribe`, and `Subscription.Run`.

Separate three concerns: what the node's code does, which subjects the server authorizes, and which durable inboxes have been created. The current SDK does not require a manifest or separate declaration of publishing intent. A future YAML file can describe requested event directions, subject versions, and subscription names, but it does not grant access or retroactively queue old events. See [proposed schema discovery](architecture.md#proposed-event-schemas-and-streams) for how independently written nodes could learn a payload contract.

### Proposed agent-invoked event tools

The current node application—not the model—subscribes, invokes its handler, and publishes follow-up events. A future harness integration could expose authorized event publish/receive operations as tools for an agent to invoke, with Alloy still enforcing subject grants and maintaining event lineage. This is a design direction only; tool shape, durable inbox ownership, acknowledgment semantics, and agent policy are open.

## Longer-term authoring patterns

For a standalone handler-based node, one possible design is:

- The user writes ordinary functions and registers them with the Alloy SDK.
- A small `main` entry point starts the node runtime.
- The running node connects to the server through the Alloy protocol; the server does **not** instantiate a Python class or TypeScript object directly.
- A future in-process adapter for trusted Go code can use the same contract as a standalone SDK node.

This gives each language an idiomatic API without making Alloy’s architecture depend on one language’s object model.

### What a node looks like

A node should be a small project rather than necessarily a single file:

```text
my-node/
├── alloy.node.yaml
├── main.py               # Or main.go / src/index.ts
├── ...                   # Normal project files
└── dependency lockfile
```

This `alloy.node.yaml` example is a candidate future schema, distinct from the implemented `node.yaml` name-and-command file described above. In this candidate layout, the manifest tells Alloy **how to start the node and what it requests**. The code tells the SDK **what to do**. Whether richer metadata must be a manifest, can be declared in code, or is needed for independently managed applications remains open. Metadata requests access; it never grants it.

```yaml
apiVersion: alloy.dev/v1alpha1
kind: Node
name: deployment-watcher
runtime: python
entrypoint: main.py

subscriptions:
  - deployment.requested.v1

publishes:
  - deployment.completed.v1

resources:
  - name: github
    operations: [deployment.read]
```

The manifest should not contain server credentials or hard-code a server. A node can be registered with different servers, subject to each server’s approval.

Built-in trigger declarations could cover webhooks, schedules, tickers, and polling, building on the legacy direction. For example, a webhook declaration could request a logical route and reference protected service credentials; secrets must not be embedded in YAML. Route approval, signature verification, dispatch behavior, and exact trigger schemas remain future design work.

### Earlier Go authoring sketch

The current [Go event API](#publish-and-subscribe-to-events) already supports plain functions and a standalone `main` package. This earlier sketch keeps a possible lifecycle/registration style for comparison; the proposed `Send` and `OnReceive` convenience API above is a separate direction.

```go
package main

import (
    "context"

    "example.com/alloy/sdk"
)

type DeploymentRequested struct {
    ID string `json:"id"`
}

func main() {
    node := alloy.NewNode("deployment-watcher")

    alloy.On(node, "deployment.requested.v1",
        func(ctx context.Context, job alloy.Job[DeploymentRequested]) error {
            // Perform work using approved resources.

            return node.Publish(ctx, "deployment.completed.v1", map[string]any{
                "id": job.Data.ID,
            })
        },
    )

    node.Run() // Connects, receives work, handles shutdown.
}
```

The exact Go API needs prototyping, especially around typed handlers and resource access. The important point is that users can write a plain function; they don’t need to implement a large interface.

For embedding, expose a constructor that registers the same handlers:

```go
func Register(node *alloy.Node) {
    alloy.On(node, "deployment.requested.v1", handleDeployment)
}
```

A Go server that imports this package could then call `Register`. This only works when the node is compiled into the server; it is **not** a way to dynamically load arbitrary Go source. It also runs with the server process’s privileges.

### Python

Use functions and an optional decorator, with a conventional entry point:

```python
from alloy import Node, Context, Job

node = Node("deployment-watcher")


@node.on("deployment.requested.v1")
async def handle_deployment(ctx: Context, job: Job):
    await ctx.publish(
        "deployment.completed.v1",
        {"id": job.data["id"]},
    )


if __name__ == "__main__":
    node.run()
```

In the future managed-execution mode, Alloy would run the project’s entry point as a separate process. Self-managed users run it themselves. Users can organize implementation into classes if they want, but Alloy shouldn’t require a class for a simple handler.

### TypeScript

Use function registration and an explicit `run` call:

```ts
import { Node } from "@alloy/sdk";

const node = new Node("deployment-watcher");

node.on("deployment.requested.v1", async (ctx, job) => {
  await ctx.publish("deployment.completed.v1", {
    id: job.data.id,
  });
});

await node.run();
```

In the future managed-execution mode, Alloy would run the compiled JavaScript entry point in its own process; self-managed applications retain their own launch/lifecycle. The project can use classes internally without making classes part of the required Alloy contract.

### Why not have the server instantiate a class?

It sounds convenient, but it creates different problems for every language:

- A Go server cannot directly instantiate Python or TypeScript classes in the way it instantiates Go types.
- Embedding multiple language interpreters complicates dependencies, failures, upgrades, memory use and portability.
- A broken node could affect the server process; remote nodes couldn’t use the same mechanism anyway.
- Dynamic Go plugins have significant portability and compatibility limitations.

A **process + protocol** boundary works locally and remotely and gives the server a consistent way to supervise, reconnect and communicate. The tradeoff is process and serialization overhead—so the optional embedded Go path is useful when that overhead matters and the code is trusted.

### What should the node “endpoint” actually be?

I would **not** require each node to start its own HTTP server or listen on a port.

Instead, the node SDK initiates a connection to the Alloy server and holds a session open:

```text
Node SDK ── connects ──► Alloy server

Server ── job over session ──► Node handler
Server ◄── ack / result ───── Node SDK
Server ◄── publish event ───── Node SDK
Server ◄── resource request ── Node SDK
```

That works well for remote machines behind NAT and avoids assigning and securing a port per node. The node’s logical endpoint is its **registered handlers and capabilities**, not a network address.

The implemented event SDK uses authenticated HTTP requests and explicit delivery acknowledgements, independently of the handshake-only session. Longer-term transports and managed reconnect remain open. An open session alone supplies no delivery or recovery guarantee.

### Lifecycle without forcing classes

Some nodes need to initialize a client, start a watcher, or close resources. Support optional hooks alongside handlers:

```python
@node.on_start
async def start(ctx):
    # Initialize local state or start a watcher.
    pass


@node.on_stop
async def stop(ctx):
    # Clean up.
    pass
```

A long-running watcher can publish events from its background task; a worker can simply register handlers. For more complex nodes, users can wrap state and handlers in a class—but that remains an application choice.

### Candidate standalone-node contract

For the handler-based authoring style, evaluate:

1. Optional declarative metadata describing how to run it and what it requests; YAML is one proposed format, not a separate node model.
2. An executable entry point that starts the SDK.
3. Zero or more event handlers and optional lifecycle hooks.
4. An SDK-managed outbound connection to the server.
5. Explicit capability approval by the server.

Embedded Go registration remains an optional trusted integration, not the foundational node model or an isolation boundary. A program with its own lifecycle may instead use Alloy only where it needs events or capabilities. The exact process, connection, and managed execution mechanisms will be decided later; the existing channel path is one experiment, not a universal node requirement.
