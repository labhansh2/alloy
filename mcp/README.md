# Native MCP connections

Alloy shares a named MCP connection, not an Alloy-maintained list of tools. Use your ordinary MCP SDK or harness against its Streamable HTTP gateway. Upstream authentication stays on the server; the consumer uses a separately provisioned Alloy token.

## Server registration

Inside a Go server setup function (`srv := server.New()`):

```go
// Imports: "alloy/mcp", "alloy/provider", "alloy/server", "os".
auth, err := provider.BearerToken(os.Getenv("NOTES_MCP_TOKEN"))
if err != nil {
    return err
}
if err := srv.AddMCP("notes-work", mcp.Config{
    URL:  "https://your-approved-mcp.example/mcp",
    Auth: auth,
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

The URL is an operator-selected endpoint, not a requirement to host your own server. It can point to a Vercel deployment, another existing HTTPS MCP server, or an explicitly configured literal-loopback HTTP service. Alloy hosts the gateway endpoint only; the upstream's operator still owns its deployment and process. No source code, tool wrappers, or server launch configuration is required to forward to a remote endpoint.

The upstream token must be supported by that service; Alloy does not copy another application's login. `Auth` may instead be custom concurrent-safe code with service-specific refresh. Optional `CheckAuth` checks setup at startup; optional `Login(ctx, mcp.LoginOptions)` participates in explicit `srv.Login`, never ordinary requests. The gateway does not invent an OAuth flow for arbitrary services. Explicitly unauthenticated upstreams require a no-op callback. Do not store real tokens in source or command arguments.

Registration and grants are separate. A grant covers the **entire connection, including tools/features added later**, not just selected tools. Provider grants and MCP grants are independent.

## Notion's hosted MCP

The first-party `alloy/mcp/notion` integration configures `https://mcp.notion.com/mcp`, explicit browser OAuth, and server-side refresh. Provide an explicit encrypted credential namespace:

```go
// Imports: "alloy/credentials", "alloy/mcp/notion".
store, err := credentials.NewStore(credentials.Namespace{
    Server: "home", Integration: "mcp.notion", Account: "work",
})
if err != nil {
    return err
}
if err := srv.AddMCP("notion-work", notion.MCP(store)); err != nil {
    return err
}
```

Grant `"notion-work"` separately with `server.Client.MCP`. Explicit `srv.Login(ctx, server.LoginOptions{Method: "browser"})` includes registered MCP login callbacks as well as providers. Notion reuses saved credentials when valid, otherwise prints/opens a browser authorization link. Normal startup and downstream requests cannot initiate browser login. OS-keyring-backed storage has no plaintext fallback; registration and rotating tokens remain server-side. Distinct server/account namespaces keep named connections separate, but are configuration labels rather than authenticated server identities.

`NOTION_MCP_TOKEN` is an optional server-only alternative and takes precedence over saved OAuth. It must be a dedicated MCP token supported by the workspace's plan, **not an ordinary Notion integration token**. See [Notion's official requirements](https://developers.notion.com/guides/mcp/get-started-with-mcp). Environment-token setup checks syntax only; remote validity is established by actual requests.

The [alpha server/node](../examples/alpha/README.md) demonstrates complete registration, `-login`, grants, and native discovery. The [SDK specification](../docs/sdk.md#notion-upstream-authentication) documents registration reuse, identity checks, refresh, and failure boundaries. No Notion process is hosted by Alloy, and this upstream login is not downstream OAuth authentication to Alloy.

## Native Go client

With a configured `*node.Node` and caller context, no `n.Run()` is needed:

```go
// Import native "github.com/modelcontextprotocol/go-sdk/mcp".
connection, err := n.MCP(ctx, "notes-work")
if err != nil {
    return err
}
client := native.NewClient(&native.Implementation{
    Name: "research-app", Version: "1",
}, nil)
session, err := client.Connect(ctx, &native.StreamableClientTransport{
    Endpoint:   connection.URL(),
    HTTPClient: connection.HTTPClient(),
}, nil)
if err != nil {
    return err
}
defer session.Close()

tools, err := session.ListTools(ctx, nil)
// Use native session.CallTool, GetPrompt, ReadResource, etc.
_ = tools
return err
```

For another native application, supply `connection.URL()` as its MCP Streamable HTTP endpoint and `Authorization: Bearer <Alloy client token>` through protected native configuration. This needs no Alloy SDK or node session in that application. The token retains all grants assigned to that client, so provision a dedicated client for each workload and do not log returned settings. Alloy does not modify application configuration for you. The current server is loopback-only; this does not enable remote machines or browser-origin clients.

## Boundaries

- Native message bodies are forwarded, not translated into Alloy APIs. Session IDs are replaced with client-bound opaque IDs; requests independently check grants, expiry, and revocation.
- Streamable HTTP supports JSON and SSE responses. Streams count against concurrency limits, have a configurable total deadline, and must be closed by callers. Revocation blocks subsequent HTTP exchanges but does not cut off already admitted streams.
- No stdio bridge, legacy HTTP+SSE, browser-origin MCP access, downstream OAuth server, catalog merging, per-tool grants, or request-triggered upstream login. Explicit integration-owned login is supported. The old internal MCP prototype remains separate.
- `n.MCP` is an access check, not an upstream readiness check. Request/session limits and in-memory session expiry can require a native client to reconnect or initialize again.

See the authoritative [SDK compatibility, lifecycle, limits, and security contract](../docs/sdk.md#native-mcp-connection-gateway) before deploying an upstream connection.
