# Native MCP connections

Register a Streamable HTTP endpoint or a trusted stdio command in Go and let authorized clients use its tools, prompts and resources through their ordinary MCP SDK. The server holds upstream credentials. The client authenticates to Alloy with its own token. A grant covers the **entire connection**, including tools added later.

## Run a stdio server from Go

Try the [self-contained example](../examples/stdio-mcp/main.go) from the repository root:

```sh
go run ./examples/stdio-mcp
```

It starts a loopback Alloy server, registers its own executable with `--stdio` and calls a tool through a normal node. Expect `hello from stdio`. No additional server, account or bridge is required.

For an installed stdio command, supply `Command` instead of `URL`. For example, to run the GitHub MCP server:

```go
// Imports: "alloy/mcp", "alloy/service". Set GITHUB_TOKEN on the server.
if err := srv.AddMCP("github", mcp.Config{
    Command: "github-mcp-server",
    Args:    []string{"stdio"},
    Env: map[string]service.Source{
        "GITHUB_PERSONAL_ACCESS_TOKEN": service.Environment("GITHUB_TOKEN"),
    },
    MaxSessions: 4,
}); err != nil {
    return err
}
```

Grant `MCP: []string{"github"}` to a client. The node calls `n.MCP(ctx, "github")` and opens the [native session](#native-go-client) as usual. Each authorized initialization starts a separate process on the **server machine**. A filesystem or browser tool sees that machine's resources. Close sessions promptly.

Use trusted executables and arguments. `Command` is an absolute path or a name on the server's trusted `PATH`. `Cwd` optionally sets an absolute working directory. Bind each required variable explicitly, including `PATH` if a launcher needs it. A missing binding or launch failure fails initialization. Diagnostics on stderr are discarded; test the command separately with the intended environment. See [limits and lifecycle](../docs/sdk-reference/mcp.md#limits).

The CLI and `server.json` still register HTTP endpoints only. For stdio in those workflows, run a bridge such as [Supergateway](https://github.com/supercorp-ai/supergateway) and register its Streamable HTTP endpoint. The bridge owns the subprocess lifecycle and must be treated as trusted infrastructure.

## Choose upstream authentication

For HTTP upstreams, a URL alone selects native negotiation in Go and in a [JSON definition](../docs/server.md#experimental-cli-server-definition):

```go
// Imports: "alloy/server", "alloy/mcp".
srv := server.New(server.WithName("home"))
if err := srv.AddMCP("notion", mcp.Config{URL: "https://mcp.notion.com/mcp"}); err != nil {
    return err
}
```

Native negotiation saves its state, so use a named server or inject a credential store for `mcp/notion`. If the endpoint requires OAuth, run explicit setup with `srv.LoginAuth(ctx, service.LoginOptions{}, "mcp/notion")`. To choose a mode explicitly, set `mcp.Config.Auth`:

- **Negotiate:** `mcp.NativeAuthorization{}` allows an initial `initialize` request to determine whether the server is public or requires OAuth setup. A challenge never starts a browser or replays the request.
- **Require OAuth:** use [mcp.Authorization](#register-an-oauth-protected-mcp-endpoint) for discovery, issuer approval and tokens bound to the exact resource. A generic HTTP OAuth declaration cannot substitute for MCP authorization.
- **Use a fixed key:** set `service.APIKey` with the header the endpoint expects, as shown below.
- **Skip negotiation for a public endpoint:** select `service.NoAuth{}`. Clients still need an Alloy grant.

See [MCP authorization](../docs/sdk-reference/mcp.md#declarative-mcp-authorization) for named profiles, protected fields and trusted Go drivers.

## Server registration

Inside a Go server setup function (`srv := server.New()`):

```go
// Imports: "alloy/mcp", "alloy/service", "alloy/server", "os".
if err := srv.AddMCP("notes-work", mcp.Config{
    URL:  "https://your-approved-mcp.example/mcp",
    Auth: service.APIKey{Header: "Authorization", Source: service.Environment("NOTES_MCP_TOKEN")},
}); err != nil {
    return err
}
if err := srv.AddClient("research-app", server.Client{
    Token: os.Getenv("ALLOY_CLIENT_TOKEN"),
    MCP:   []string{"notes-work"},
}); err != nil {
    return err
}
return srv.Run(ctx)
```

Replace the example URL with the approved HTTPS endpoint or a literal-loopback HTTP URL. The upstream operator owns its deployment. Provision `NOTES_MCP_TOKEN` in the server environment and use a separate random [Alloy client token](../docs/sdk-reference/server.md#client-permissions) for the application. Keep both out of source files and command arguments.

## Register an OAuth-protected MCP endpoint

Use the same gateway registration for OAuth. The SDK owns OAuth login, storage, and refresh; the application supplies settings, not protocol code:

```go
// Imports: "alloy/server", "alloy/mcp".
srv := server.New(server.WithName("home"))
config := mcp.Config{URL: "https://mcp.example.com/tools", Auth: mcp.Authorization{}}
if err := srv.AddMCP("notes-work", config); err != nil {
    return err
}
```

Grant `"notes-work"` separately with `server.Client.MCP`. Run `srv.LoginAuth(ctx, service.LoginOptions{}, "mcp/notes-work")` explicitly to authorize; startup inspects local state. Requests can reuse or renew saved credentials without opening a browser. Use a separate profile/record for each resource and account.

For an external or ambiguous issuer, set `Issuer` to the approved URL advertised by the upstream. If dynamic registration is unavailable, supply a registered public `ClientID` and its exact loopback `RedirectURL`. Add the scopes required by the service. See [OAuth fields and restrictions](../docs/sdk-reference/mcp.md#upstream-oauth) for metadata overrides, introspection and account continuity.

The [alpha example](../examples/alpha/README.md#notion-hosted-mcp) configures Notion using this same API. See [OAuth mechanics](../docs/server.md#upstream-mcp-oauth) and the [API reference](../docs/sdk-reference/mcp.md#upstream-oauth) for credential and trust boundaries.

## Public HTTPS access

For a hosted consumer, [configure an external HTTPS proxy](../server/README.md#remote-access). Create a node with that HTTPS origin and a dedicated MCP-only token. Call `n.MCP(ctx, name)` and share the resulting endpoint and token only with the intended consumer.

## Native Go client

With a configured `*node.Node` and caller context, no `n.Run()` is needed:

```go
// Import "alloy/mcp".
connection, err := n.MCP(ctx, "notes-work")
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

- **Resolution succeeds but initialization fails:** check upstream availability and run explicit login when required. Resolution checks only the Alloy grant.
- **A previously valid session returns 404:** open a new session. Mappings expire and do not survive a server restart.
- **A stream cannot start:** close unused sessions and streams, then check [capacity and timeout settings](../docs/sdk-reference/mcp.md#limits). Revocation prevents new exchanges; an admitted stream can continue.

See [session handling](../docs/server.md#native-mcp-connection-gateway) for how Alloy binds session IDs to clients.
