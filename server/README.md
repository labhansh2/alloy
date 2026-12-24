# Embed an Alloy server in Go

Use `alloy/server` to run a capability server in your Go application. Define its resources and access policy in code, then run it under your application's context. You do not need a CLI daemon or `server.json`. The examples use the repository's `alloy` module and assume a caller context `ctx`.

## Register a resource and a client

This server exposes one provider to a worker. Generate a protected random [client token](../docs/sdk-reference/server.md#client-permissions) and pass the same value to the [worker](../node/README.md#connect-to-a-server). Use a distinct token for each client.

```go
// Imports: "alloy/server", "alloy/provider/openai".
srv := server.New(server.WithName("example"))
if err := srv.AddProvider("openai", openai.Provider()); err != nil {
    return err
}
if err := srv.AddClient("worker", server.Client{
    Token:     protectedAlloyToken,
    Providers: []string{"openai"},
}); err != nil {
    return err
}
// Configure any other resources and clients before this point.
return srv.Run(ctx)
```

`WithName` provides the default durable namespace. It grants no access and does not publish the server. To provision the key, use a separate setup path after registration and before `Run`:

```go
// Additional import: "alloy/service".
return srv.LoginAuth(ctx, service.LoginOptions{}, "provider/openai")
```

A successful setup saves the managed credential for future starts. For other methods, see [authentication setup](../service/README.md#explicit-setup-and-inspection). Keep the upstream key on the server.

## Let trusted local programs connect by name

To use the same provider from applications running under your OS account, construct the server with:

```go
srv := server.New(
    server.WithName("example"),
    server.WithAccess(server.SameUser()),
)
```

Register the provider and call `srv.Run(ctx)` as above. A [local Go program](../node/README.md#discover-a-same-user-server) can use `ServerName: "example"` after readiness. It does not need `AddClient` or a copy of the bearer token. Same-user access covers every configured resource and event subject. Keep the private binding on this machine and use a separate scoped token for each worker that cannot read it. `AddClient` and named discovery can coexist. See [same-user access](../docs/security.md#same-user-access) for filesystem requirements and the trust boundary.

## Compose resources

Declare [shared auth profiles](../service/README.md#optional-named-sharing) before their consumers. Register [HTTP services](../service/README.md), [providers](../provider/README.md) and [MCP endpoints](../mcp/README.md) before [harness profiles](../harness/README.md). Then grant each client just the resources it needs.

The [native connections server](../examples/native-connections/server/main.go) shares two MCP connections between applications. Only the inbox reviewer can use Gemini; only the briefing program can use GitHub. The code below replaces the worker registration above and assumes the example's resources exist.

```go
// Imports: "alloy/server", "os". The resources are already registered.
if err := srv.AddClient("inbox-review", server.Client{
    Token:     os.Getenv("ALLOY_INBOX_TOKEN"),
    MCP:       []string{"agentmail", "notion"},
    Providers: []string{"google"},
}); err != nil {
    return err
}
if err := srv.AddClient("daily-brief", server.Client{
    Token: os.Getenv("ALLOY_BRIEF_TOKEN"),
    HTTP:  []string{"github"},
    MCP:   []string{"agentmail", "notion"},
}); err != nil {
    return err
}
```

## Grant event access

To use the [Go worker example](../node/README.md#consume-and-publish-events), add this field to the worker's `server.Client` literal:

```go
Events: server.EventGrants{
    Subscribe: []string{"research.requested.v1"},
    Publish:   []string{"research.completed.v1"},
},
```

Grant the producer permission to publish requests and the result consumer permission to subscribe to completions. Distinct server names select independent [event databases](../docs/sdk-reference/server.md#event-storage-and-logging) by default.

## Choose durable storage

Restart with the same alias, namespace, OS user config directory and `ALLOY_HOME` to reopen your managed credentials and events. The default named SQLite file lives at `alloy/servers/<sha256-of-namespace>/events.sqlite` under the OS user config directory. Managed credentials are stored separately in the encrypted credential store. If a different project also uses the alias `example`, give it its own stable namespace, for example `server.New(server.WithName("example"), server.WithStorageNamespace("lab.example"))`. Changing the namespace selects different managed credentials as well as a different default event file; it does not move existing data. A namespace already bound to another alias or Alloy home fails registration or startup. Distinct namespaces do not allow two same-user publishers with the same name in one Alloy home.

Older Go servers shared one default event file. If it exists and this server has no named database yet, implicit selection fails before readiness. To keep the existing managed credentials and start isolated events, set `server.WithStorageNamespace("example")` alongside `server.WithName("example")`. To keep using the old history, first verify which server owns it, stop other users of the file and configure its path before every start:

```go
// Additional imports: "os", "path/filepath".
dir, err := os.UserConfigDir()
if err != nil {
    return err
}
return srv.SetEventStorePath(filepath.Join(dir, "alloy", "events", "events.sqlite"))
```

## Recover an unversioned event store

Older stores recorded a bare owner. A local label and a registered client could share that name. Stop all writers and take a private SQLite backup (including committed WAL data). Inspect the database offline with `PRAGMA user_version;` and, for version 0, `SELECT owner, name, subject FROM subscriptions;`. Verify who owned each inbox from deployment records. If ownership is unknown or a single inbox mixed both sources, keep the backup and leave the store offline until you can authorize one recipient for its entire history.

For example, suppose a scoped worker owned the jobs subscription and a local app called worker owned the alerts subscription. Run this once in trusted Go setup code, supplying the original database path and **all** rows:

```go
return server.MigrateEventStore(ctx, path, map[server.LegacySubscription]string{
    {Owner: "worker", Name: "jobs", Subject: "research.requested.v1"}: "scoped",
    {Owner: "worker", Name: "alerts", Subject: "alerts.v1"}: "local",
})
```

The [upgrade](../docs/sdk-reference/server.md#legacy-event-recovery) keeps producers and delivery history intact. Running work returns to pending with its old lease invalidated. If migration returns an error, check `PRAGMA user_version` before retrying: it can report a close error after commit. If the version is still 0, correct the mapping or storage issue and retry. At version 1, restart with the same path and intended grants. Older binaries cannot use the upgraded store.

## Run and stop

`Run` blocks until cancellation or failure. When starting it in a goroutine, monitor its result alongside `srv.Ready()` and cancellation. For the default loopback listener, after readiness pass `"http://" + srv.Addr()` to scoped clients. If same-user access is enabled, the private resource binding is available at readiness. On graceful shutdown the server withdraws it before closing resources and releases its name last. A stale record after a crash does not resolve. After either kind of restart, create a fresh node and discard any old resolved native clients. See [lifecycle guarantees](../docs/sdk-reference/server.md#running-the-server).

Cancel the context and wait for `Run` to return before exiting. Construct a fresh server for a restart.

See the [Alpha server](../examples/alpha/README.md#run) for a runnable setup and the [server reference](../docs/sdk-reference/server.md) for lifecycle and grant contracts.

## Remote access

For an operator-managed reverse proxy or tunnel on the same machine, choose a predictable loopback port:

```go
srv := server.New(server.WithListenAddr("127.0.0.1:8080"))
```

Register scoped clients before `Run`. Keep `SameUser()` servers private. To serve a container or cloud host behind a load balancer, bind a private IP or explicitly use `0.0.0.0:8080`. Restrict that HTTP port to the trusted proxy and secure the network between them.

Terminate TLS at the proxy. Forward the original paths and authorization headers, support WebSocket upgrades and allow streaming responses without buffering. Forwarding the port makes **all routes** reachable unless the proxy filters them. See [security boundaries](../docs/security.md#remote-access) and the [external ngrok example](../examples/alpha/inference.md#publish-mcp-through-ngrok).

Give remote nodes the trusted HTTPS origin, for example `https://alloy.example.com`, and their own scoped token. The same `MCP`, `Provider` and `HTTP` methods resolve against that origin. `Ready` only covers Alloy startup; the operator starts, monitors and stops the proxy separately.
