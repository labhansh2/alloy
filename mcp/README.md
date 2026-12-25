# Native MCP connections

Register a remote MCP endpoint with `URL` or launch a local program with `Command`. In both cases, a node resolves the connection by name and uses a native MCP client over Streamable HTTP. The Alloy server owns upstream credentials and runs any subprocesses.

## Server registration

Here's a Go server that gives one application access to Notion. The examples use `alloy/server`, `alloy/mcp` and, for explicit credentials, `alloy/service`.

```go
func run(ctx context.Context, clientToken string) error {
    srv := server.New(server.WithName("home"))

    if err := srv.AddMCP("notion", mcp.Config{
        URL: "https://mcp.notion.com/mcp",
    }); err != nil {
        return err
    }

    if err := srv.AddClient("research-app", server.Client{
        Token: clientToken,
        MCP:   []string{"notion"},
    }); err != nil {
        return err
    }

    return srv.Run(ctx)
}
```

`AddMCP` registers the connection. `AddClient` grants access to **all its tools**, including future additions. Give the app a separate random [Alloy client token](../docs/sdk-reference/server.md#client-permissions). To also grant the [GitHub command below](#run-a-stdio-server-from-go), register it before `AddClient` and set `MCP: []string{"notion", "github"}`.

The URL-only form negotiates authentication. For a protected endpoint like Notion, plan an [explicit login](#inspect-and-authorize-a-connection) before using its tools.

## Choose upstream authentication

Use these `mcp.Config` examples as alternatives in `srv.AddMCP(name, cfg)`. Replace `.example` URLs with your own endpoints. Use HTTPS, or HTTP on a literal loopback address for a local service.

### Let the endpoint negotiate

```go
cfg := mcp.Config{URL: "https://mcp.notion.com/mcp"}
```

Omitting `Auth` selects `mcp.NativeAuthorization{}`, just like a URL-only [JSON definition](../docs/server.md#experimental-cli-server-definition). Alloy permits an initial `initialize` request while the endpoint's requirements are unknown. A valid result establishes public access. A `401` requires OAuth setup, even if earlier calls succeeded. Alloy never starts a browser or replays the challenged call automatically.

Native negotiation and OAuth save state. Use `server.WithName("home")` as above or [inject a credential store](../docs/sdk-reference/credentials.md) for `mcp/<name>`.

### Connect to a known public server

```go
cfg := mcp.Config{
    URL:  "http://127.0.0.1:8080/mcp",
    Auth: service.NoAuth{},
}
```

This skips upstream negotiation and needs no credential store. The client still needs an Alloy grant.

### Send a bearer token or API key

```go
cfg := mcp.Config{
    URL: "https://notes.example/mcp",
    Auth: service.APIKey{
        Header: "Authorization",
        Source: service.Environment("NOTES_MCP_TOKEN"),
    },
}
```

Set `NOTES_MCP_TOKEN` on the Alloy server. `Authorization` sends `Bearer <token>`. For a service expecting a raw key, change `Header` to its header name, such as `X-API-Key`. To store the key through explicit setup instead, use `Source: service.Managed()` with a named server or injected store.

### Register an OAuth-protected MCP endpoint

Use `Auth: mcp.Authorization{}` to require OAuth from the start. If the service advertises a separate issuer and requires a pre-registered public client, supply those settings together:

```go
cfg := mcp.Config{
    URL: "https://notes.example/mcp",
    Auth: mcp.Authorization{
        Issuer:      "https://login.example",
        ClientID:    "registered-public-client-id",
        RedirectURL: "http://127.0.0.1:8765/oauth/callback",
        Scopes:      []string{"notes.read"},
    },
}
```

Approve only an issuer advertised by the endpoint. Match the registered redirect URL exactly. Omit `ClientID` and `RedirectURL` together for dynamic registration. The [Notion example](../examples/alpha/README.md#notion-hosted-mcp) also uses introspection and account identity fields. See the [OAuth reference](../docs/sdk-reference/mcp.md#upstream-oauth) for restrictions.

### Inspect and authorize a connection

After registration, use the resource ID `mcp/notion` for setup and the shorter name `notion` in client grants and node lookups.

```go
status, err := srv.AuthStatus(ctx, "mcp/notion")
if err != nil {
    return err
}
fmt.Println(status.State)
```

Inspection reads local state. `unknown` means negotiation hasn't established the endpoint's requirements yet. If you know OAuth is required or see `setup_required`, run this from an explicit setup action:

```go
if err := srv.LoginAuth(ctx, service.LoginOptions{}, "mcp/notion"); err != nil {
    return err
}
```

An external issuer or a missing client registration may require [additional configuration](../docs/sdk-reference/mcp.md#setup-errors). Once authorized, ordinary requests can renew saved credentials without prompting.

## Run a stdio server from Go

For a self-contained demo, run `go run ./examples/stdio-mcp` from the repository root. The [example](../examples/stdio-mcp/main.go) starts its own child, calls a tool through a node and prints `hello from stdio`.

For an installed program that speaks MCP on stdin and stdout, the minimal configuration is:

```go
cfg := mcp.Config{Command: "/opt/tools/notes-mcp"}
```

For a command that needs arguments, a working directory and a token, configure each on the server:

```go
if err := srv.AddMCP("github", mcp.Config{
    Command: "github-mcp-server",
    Args:    []string{"stdio"},
    Cwd:     "/srv/workspace",
    Env: map[string]service.Source{
        "GITHUB_PERSONAL_ACCESS_TOKEN": service.Environment("GITHUB_TOKEN"),
    },
}); err != nil {
    return err
}
```

- **Executable:** install it on the Alloy host. Use an absolute path or a name on its trusted `PATH`. Arguments go directly to the executable. `Cwd` defaults to the server's working directory; supply an existing absolute directory to override it.
- **Environment:** stdio children receive `HOME` for the server user (`USERPROFILE` too on Windows) and a `PATH` containing unique absolute entries from the server's `PATH`; empty and relative entries are excluded. The example maps `GITHUB_PERSONAL_ACCESS_TOKEN` from the server's `GITHUB_TOKEN` at launch. `Env` adds or overrides variables using explicit server environment references, so credentials and other ambient variables are not copied automatically. Leave HTTP `Auth` unset.
- **Lifetime:** each authorized initialization starts one child under the server's OS account. Its filesystem and network access are those of the host. Use trusted commands. Closing the session, expiry, revocation and shutdown stop the child.

The CLI and `server.json` accept HTTP endpoints only. To use stdio there, run a trusted bridge such as [Supergateway](https://github.com/supercorp-ai/supergateway) and register its Streamable HTTP endpoint.

## Limit requests and sessions

Both transports accept the same five limits. For example, cap an expensive stdio program at four processes across all clients while allowing concurrent requests within a session:

```go
cfg := mcp.Config{
    Command:               "/opt/tools/notes-mcp",
    MaxSessions:           4,
    SessionTTL:            time.Hour,
    MaxConcurrentRequests: 16,
    Timeout:               2 * time.Minute,
    MaxRequestBytes:       2 << 20, // 2 MiB
}
```

`SessionTTL` runs from creation, even during active use. `Timeout` bounds one exchange, including an SSE stream. Each open stream occupies a request slot, so leave room for callbacks and cancellation. Defaults are 30 minutes per session, 5 minutes per exchange, 64 concurrent exchanges, 1 MiB per upload and 16 stdio or 1,024 HTTP sessions. See [limits and lifecycle](../docs/sdk-reference/mcp.md#limits).

## Public HTTPS access

For a hosted consumer, [configure an external HTTPS proxy](../server/README.md#remote-access). Create a node with that HTTPS origin and a dedicated MCP-only token. Call `n.MCP(ctx, name)` and share the resulting endpoint and token only with the intended consumer.

## Native Go client

With a configured `*node.Node` and caller context, no `n.Run()` is needed:

```go
// Import "alloy/mcp".
connection, err := n.MCP(ctx, "notion")
if err != nil {
    return err
}
session, err := mcp.Connect(ctx, connection)
if err != nil {
    return err
}
defer session.Close()

tools, err := session.ListTools(ctx, nil)
// Use native session.CallTool, GetPrompt, ReadResource, etc.
_ = tools
return err
```

`mcp.Connect` returns the native SDK session, with native version negotiation and no transport retries or standalone SSE listener. For custom client capabilities/options, construct a native client from the connection settings directly. The [native connections example](../examples/native-connections/README.md) shows ordinary nodes sharing AgentMail, Notion, and local MCP connections under separate grants.

For another native application, supply `connection.URL()` as its MCP Streamable HTTP endpoint and `Authorization: Bearer <Alloy client token>` through protected native configuration. This needs no Alloy SDK or node session in that application. The token retains all grants assigned to that client, so provision a dedicated client for each workload and do not log returned settings. Alloy does not modify application configuration for you. Local settings work only on the server host. Browser-origin clients are unsupported.

## Troubleshooting

- **Resolution succeeds but initialization fails:** resolution checks only the Alloy grant. For HTTP, check availability and login status. For stdio, check `Cwd`, the built-in `HOME`/`USERPROFILE`/`PATH` baseline, and explicit environment bindings. An unset explicit source identifies both variable names in its error. Alloy discards child stderr because it may contain credentials; consult the command's documentation or run it separately with the intended environment to discover additional requirements.
- **A previously valid session returns 404:** open a new session. Mappings expire and do not survive a server restart.
- **A stream cannot start:** close unused sessions and streams, then check [capacity and timeout settings](../docs/sdk-reference/mcp.md#limits). Excess requests or sessions return `503`. Revocation stops stdio sessions; admitted HTTP upstream streams can finish.

See [session handling](../docs/server.md#native-mcp-connection-gateway) for how Alloy binds session IDs to clients.
