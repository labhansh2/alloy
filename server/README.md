# Embed an Alloy server in Go

Use `alloy/server` when your application owns startup, shutdown and client grants. For a personal server managed by the CLI, follow the [CLI guide](../cmd/alloy/README.md). The examples use the repository's `alloy` module and assume a caller context `ctx`.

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

`WithName` selects a stable namespace for managed credentials. To provision the key, use a separate setup path after registration and before `Run`:

```go
// Additional import: "alloy/service".
return srv.LoginAuth(ctx, service.LoginOptions{}, "provider/openai")
```

A successful setup saves the managed credential for future starts. For other methods, see [authentication setup](../service/README.md#explicit-setup-and-inspection). Keep the upstream key on the server.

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

Restart with the same name, OS user config directory and `ALLOY_HOME` to reopen your credentials and events. If another project also uses the alias `example`, give that project its own stable namespace, for example `server.New(server.WithName("example"), server.WithStorageNamespace("lab.example"))`. Changing the namespace also selects different managed credentials. A namespace already bound to another alias or Alloy home fails registration or startup.

Older Go servers shared one default event file. If it exists and this server has no named database yet, `Run` returns an error requiring an explicit choice. To keep the existing managed credentials and start isolated events, set `server.WithStorageNamespace("example")` alongside `server.WithName("example")`. To keep using the old history, first verify which server owns it, stop other users of the file and configure its path before every start:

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

The [upgrade](../docs/sdk-reference/server.md#legacy-event-recovery) keeps producers and delivery history intact. Running work returns to pending with its old lease invalidated. If the transaction failed and the version remains 0, correct the mapping or storage issue and retry. At version 1, restart with the same path and the intended grants. Older binaries cannot use the upgraded store.

## Run and stop

`Run` blocks until cancellation or failure. When starting it in a goroutine, monitor its result alongside `srv.Ready()` and cancellation. After readiness, pass `"http://" + srv.Addr()` to scoped clients. To use same-user discovery, add `server.WithAccess(server.SameUser())` alongside `WithName` and configure trusted local nodes with `node.Config.ServerName`. The private binding is available at readiness; clients must resolve it again after restart. See [same-user access](../docs/sdk-reference/server.md#same-user-access).

An optional [MCP tunnel](../tunnel/README.md) has separate readiness and requires scoped access. Cancel the context and wait for `Run` to return before exiting. Construct a fresh server for a restart.

See the [Alpha server](../examples/alpha/README.md#run) for a runnable setup and the [server reference](../docs/sdk-reference/server.md) for lifecycle and grant contracts.
