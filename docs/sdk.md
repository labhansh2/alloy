# SDK guide

Use the Alloy SDK to **connect ordinary programs to shared capabilities and events**, or to embed a server in a Go application. It supplies connections and coordination, not a replacement for native provider/MCP SDKs or your application's lifecycle.

For signatures, fields, defaults, and exact behavior, use the [SDK API reference](sdk-reference/README.md). This guide introduces the main concepts with small excerpts; runnable setups live in [alpha examples](../examples/alpha/README.md).

## Choose the surface you need

- **Go server SDK:** construct and embed a server, register connections/profiles, and grant client access.
- **Go node SDK:** resolve native connections, publish/handle events, and optionally establish a handshake session.
- **Experimental TypeScript node SDK:** consume the same Go server through native connections, profiles, and events. It is unpublished and requires a trusted fetch transport; see [local setup](../sdk/typescript/README.md).

Current Go imports use the repository's module path `alloy`; examples assume this module or an appropriate module replacement. There is no Python SDK today. Future JSON server definitions, richer YAML, callable agents, and remote execution are designs in [Servers](server.md), [Nodes](node.md), and [Architecture](architecture.md), not current SDK APIs.

## Embed a server

An application owns the server's startup and shutdown:

```go
// Imports: "alloy/server", "alloy/provider/openai".
srv := server.New()
if err := srv.AddProvider("openai", openai.Provider()); err != nil {
    return err
}
if err := srv.AddClient("worker", server.Client{
    Token:     protectedAlloyToken,
    Providers: []string{"openai"},
}); err != nil {
    return err
}
return srv.Run(ctx)
```

Register capabilities and clients before `Run`; registering a connection does not grant access. Run explicit upstream login when needed before starting—ordinary startup never opens a browser. `Run` blocks until cancellation/failure and each server instance runs once. See [server reference](sdk-reference/server.md) and [current embedding](server.md#current-go-embedding-and-integrations).

For a normal CLI-managed personal server, use the CLI rather than write a custom application just to own the daemon. Go embedding remains a separate application-owned mode, not code silently merged with a CLI definition.

## Connect an existing program

```go
// Import "alloy/node".
n, err := node.New(node.Config{
    Name:        "worker",
    ServerURL:   serverURL,
    ClientToken: protectedAlloyToken,
})
if err != nil {
    return err
}
```

Construction validates without starting connections/processes. The token is an Alloy credential, not an upstream API key; the name is metadata, not identity. Current explicit bindings connect locally. Go programs on the same user's CLI installation may instead use `ServerName: "teralith"`, without URL/token fields; that intentionally enables broad same-user access, not remote enrollment.

Keep your application's main loop, dependency tooling, and cancellation model. A node need not be a new project or adopt a manifest. See [node usage](node.md) and [binding/API details](sdk-reference/node.md#configuration-and-construction).

## Use native connections

Resolve an authorized connection, then use the native SDK:

```go
connection, err := n.Provider(ctx, "openai")
if err != nil {
    return err
}
client := openai.Client(connection) // import "alloy/provider/openai"
// Use the native client's Responses or other supported APIs.
```

The same pattern applies to `n.MCP(ctx, name)`: supply its settings to a native MCP client and use tools, prompts, and resources normally. `n.PublicMCP` discovers an explicitly published MCP endpoint when a tunnel is ready. Resolving settings checks access; it is not an upstream health probe or a new login.

Connection settings retain the client's Alloy authority, not upstream secrets or a newly narrowed token. Provider and MCP access are independent grants. Your application owns native request cancellation, retries, and stream/session cleanup. See [provider reference](sdk-reference/providers.md), [MCP reference](sdk-reference/mcp.md), and [native MCP examples](../mcp/README.md). Forwarding and credential flow are explained in [server request processing](server.md#current-server-request-processing).

## Durable events between Go nodes

Events let independently useful programs build on one another's work. The server authorizes publish/subscribe directions separately; handlers run inside the consuming program.

```go
inbox, err := n.Subscribe(ctx, "research", "research.requested.v1")
if err != nil {
    return err
}
return inbox.Run(ctx, func(ctx context.Context, event node.Event) error {
    // Validate event.Payload and perform the application's work.
    _, err := n.Publish(ctx, "research.completed.v1", map[string]string{
        "request": event.ID,
    })
    return err
})
```

Create a durable subscription before publishing work that must wait through consumer downtime. New subscriptions do not backfill earlier history. Delivery is at least once; deduplicate side effects and do not assume that publishing a result and acknowledging its input are atomic. Publishing with this handler context on the same Go node preserves lineage.

See [node event usage](node.md#publish-and-subscribe-to-events), [delivery/API details](sdk-reference/node.md#durable-events), and [server storage mechanics](server.md#event-coordination-and-storage).

## Harness profiles

A harness profile is a composition recipe, not a running agent:

```go
err := srv.AddHarnessProfile("research", harness.Profile{
    Provider: "openai",
    MCP:      []string{"notes"},
    Codex:    &harness.CodexOptions{Model: "selected-model"},
})
```

Register dependencies first and grant the client both profile access and the independent provider/MCP permissions. `n.HarnessProfile(ctx, "research")` resolves native settings; the application still runs the harness and owns its workspace/sessions. Codex and OpenCode composition are implemented; full harness-specific configuration coverage is later work. `harness/opencode.Config` renders native JSON without writing files or launching anything.

See [harness reference](sdk-reference/harness.md), [composition direction](server.md#harness-options-compose-approved-capabilities), and the [native relay example](../examples/alpha/events.md#run-the-codexopencode-event-relay).

## Node configuration and optional session

Provider, MCP, profile, and event operations do **not** require `n.Run`. That Go method maintains an optional handshake-only session; it is not an event loop or a prerequisite for one-shot calls. Programs that use it own its context and handle disconnection themselves. See [session contract](sdk-reference/node.md#optional-handshake-session).

Likewise, node YAML is optional project metadata, not permission or a mandatory lifecycle framework. Current `node.LoadDefinition` accepts only a name and optional command; richer needs/agent declarations remain [proposals](node.md#proposed-optional-node-declarations).

## Authentication integrations and storage

Known integrations handle their own upstream authentication; native clients receive Alloy connection settings. Current helpers support managed OpenAI account/API-key setup, and environment or explicitly managed Google/Anthropic API keys. Generic `mcp.OAuth` handles supported upstream MCP OAuth. Check each integration's eligibility and protocol limits rather than treating vendor credentials as interchangeable.

Custom Go integrations can use provider/MCP auth/setup callbacks and inject an opaque `credentials.Store`. The store supplies locking/persistence, not a universal OAuth schema or grant. See [provider helpers](sdk-reference/providers.md), [OAuth settings](sdk-reference/mcp.md#upstream-oauth), and [credential reference](sdk-reference/credentials.md). Broader declarative auth and executable extensions belong in [server design](server.md), not an additional SDK abstraction hierarchy.

## TypeScript usage

The experimental node consumer follows the same connection/event concepts, using promises, `AbortSignal`, and explicit handler-context publication for lineage. It does not implement Go's optional handshake or read CLI runtime bindings.

Use the [TypeScript API reference](sdk-reference/typescript.md), [build/native-client guide](../sdk/typescript/README.md), and [short node example](node.md#typescript-usage). Applications own payload validation, trusted transport selection, cleanup, and supervision in both languages.

## Where to go next

- [SDK reference](sdk-reference/README.md): exact public APIs and defaults.
- [Servers](server.md): definitions, setup, connection forwarding, and upstream credentials.
- [Nodes](node.md): application integration, event handling, and lifecycle ownership.
- [Security](security.md): current trust boundaries and known limitations.
- [Architecture](architecture.md): system boundaries, pairing, and future distribution questions.
