# Use Alloy from a Go program

Import `alloy/node` in an existing Go module that can resolve the repository's `alloy` module. Start an [embedded Go server](../server/README.md) first. You can also use the experimental [CLI daemon](../cmd/alloy/README.md). No project manifest or background session is required.

## Connect to a server

Supply the listening address and protected token assigned to this client. Use the address printed by the server in place of the illustrative port.

```go
// Import "alloy/node".
n, err := node.New(node.Config{
    Name:        "deployment-watcher",
    ServerURL:   "http://127.0.0.1:8080", // Use the running server's address.
    ClientToken: protectedAlloyToken,
})
if err != nil {
    return err
}
```

For a container with a compatible local route, use the explicit `host.docker.internal` endpoint and the server's port. Pass only the scoped token assigned to that workload. See the [Docker example](../examples/isolated-client/README.md).

## Discover a same-user server

For an embedded server configured with [same-user access](../server/README.md#let-trusted-local-programs-connect-by-name), run the program under the same OS user and Alloy home (`ALLOY_HOME`, default `~/.alloy`):

```go
n, err := node.New(node.Config{
    Name:       "deployment-watcher",
    ServerName: "example",
})
if err != nil {
    return err
}
```

Omit `ServerURL` and `ClientToken`. `New` reads the private live binding from disk without sending a request. This grants full local resource access. If discovery fails, check that `Run` succeeded and reached readiness, and that the server name, Alloy home and [filesystem requirements](../docs/security.md#same-user-access) match. Recreate the node and its native clients after a restart. See [binding constraints](../docs/sdk-reference/node.md#configuration-and-construction).

## Resolve a connection

Use the name the server registered. Resolution checks the client's grants and returns Alloy settings. It neither checks upstream health nor issues a narrower token. Each gateway request checks authorization again, even inside a long-lived MCP session. Keep resolved settings private and set deadlines for native calls.

### HTTP API

Call `n.HTTP(ctx, "deployment-control")`. Build a request under `conn.BaseURL()` and send it with `conn.HTTPClient()`. The client attaches the Alloy token within that gateway path. See the [HTTP request example](../service/README.md#register-and-use-an-http-api).

### Inference provider

Call `n.Provider(ctx, "router")`. For an OpenRouter registration, `openrouter.Client(conn)` configures the OpenAI SDK with the Alloy endpoint and token. If configuring an SDK yourself, supply both `conn.BaseURL()` and `conn.Token()`: the provider's `HTTPClient()` leaves authentication to the SDK. See [native client examples](../provider/README.md#use-native-sdks-on-a-node).

### MCP server

Call `n.MCP(ctx, "notes-work")`, then `mcp.Connect(ctx, conn)` to open a native session. Close the session when finished. For a remote server, set `ServerURL` to its trusted HTTPS origin and use the same `n.MCP` call. See the [Go MCP client](../mcp/README.md#native-go-client).

### Harness profile

Call `n.HarnessProfile(ctx, "research")` to resolve a provider, optional MCP connections and native Codex or OpenCode options together. The server checks the profile and each dependency. Your program chooses a workspace and starts the harness. See [harness setup](../harness/README.md).

### Run an example

The [Alpha minimal node](../examples/alpha/README.md#run) first lists Notion tools, then streams an OpenAI response. [Configure the client token](../examples/alpha/README.md#configure-the-client-token) and [authenticate both services](../examples/alpha/README.md#authenticate-the-server) before running it. For an inference-only call, use the [OpenAI smoke test](../examples/native-connections/README.md#nodes-and-shared-resources).

## Consume and publish events

Give the worker a subscribe grant for `research.requested.v1` and a publish grant for `research.completed.v1`. [Configure these grants](../server/README.md#grant-event-access) before starting the server. Start the worker first so its named inbox exists before the first request.

```go
inbox, err := n.Subscribe(ctx, "research", "research.requested.v1")
if err != nil {
    return err
}
return inbox.Run(ctx, func(ctx context.Context, event node.Event) error {
    // Validate event.Payload and deduplicate side effects using event.ID.
    _, err := n.Publish(ctx, "research.completed.v1", map[string]string{
        "request": event.ID,
    })
    return err
})
```

In a separate program with a publish grant for the request subject:

```go
id, err := producer.Publish(ctx, "research.requested.v1", map[string]string{
    "source": "notion",
})
```

The returned ID confirms acceptance. Reuse the inbox name and its owner when restarting the worker: use the same registered client name for scoped access or the same node name for same-user access. These owners are separate even if their names match. Pass the handler context to `Publish` on the same node to preserve lineage. Handle duplicate deliveries and observe cancellation. See the [event contract](../docs/sdk-reference/node.md#durable-events) and [runnable demo](../examples/alpha/events.md#run-the-durable-event-demo).

## Optional handshake

Use `n.Run(ctx)` only when you need an observable session. Monitor its return value alongside `n.Ready()` and context cancellation: startup can fail before readiness. Create a fresh node to reconnect. See the [session contract](../docs/sdk-reference/node.md#optional-handshake-session).
