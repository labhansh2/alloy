# Native MCP connections

The CLI's [JSON-first service model](../docs/server.md#json-first-server-definition) compiles into shared Go declarations. URL-only MCP entries select native negotiation (`NativeAuthorization{}` in Go); explicit key/OAuth/no-auth overrides remain available. MCP discovery still approves the protecting authorization server and binds tokens to the specific resource. A REST/API token or another MCP audience is not automatically interchangeable. Cross-language tools may use native MCP; managed stdio ownership and executable auth extensions remain proposals.

Alloy shares a named MCP connection, not an Alloy-maintained list of tools. Use your ordinary MCP SDK or harness against its Streamable HTTP gateway. Upstream authentication stays on the server; the consumer uses a separately provisioned Alloy token.

## Shared declarative authentication

`mcp.Config.Authentication` accepts common inline/named auth declarations. Use `mcp.Authorization{...}` for MCP-specific OAuth, not generic HTTP OAuth; discovery, issuer/resource binding, and sessions remain MCP-owned. See the [HTTP/auth guide](../service/README.md) for setup and compatibility. Existing callback and `mcp.OAuth` examples below remain supported.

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

The upstream token must be supported by that service; Alloy does not copy another application's login. `Auth` may instead be custom concurrent-safe code with service-specific refresh. Optional `CheckAuth` checks setup at startup; optional `Login(ctx, mcp.LoginOptions)` participates in explicit `srv.Login`, never ordinary requests. Use the SDK’s OAuth configuration below for supported upstream OAuth servers. Explicitly unauthenticated upstreams require a no-op callback. Do not store real tokens in source or command arguments.

Registration and grants are separate. A grant covers the **entire connection, including tools/features added later**, not just selected tools. Provider grants and MCP grants are independent.

## Register an OAuth-protected MCP endpoint

Use the same gateway registration for OAuth. The SDK owns OAuth login, storage, and refresh; the application supplies settings, not protocol code:

```go
// Imports: "alloy/credentials", "alloy/mcp".
store, err := credentials.NewStore(credentials.Namespace{
    Server: "home", Integration: "mcp.oauth.notes", Account: "work",
})
if err != nil {
    return err
}
config, err := mcp.OAuth(mcp.OAuthConfig{
    URL:   "https://mcp.example.com/tools",
    Store: store,
})
if err != nil {
    return err
}
if err := srv.AddMCP("notes-work", config); err != nil {
    return err
}
```

Grant `"notes-work"` separately with `server.Client.MCP`. Run `srv.Login(ctx, server.LoginOptions{Method: "browser"})` explicitly before startup to authorize; regular startup and requests reuse or refresh saved credentials without opening a browser. Use a separate store record for each resource and account.

- **Discovery:** Alloy reads path-based protected-resource metadata and verifies the resource URL. Set `ResourceMetadataURL` if metadata lives elsewhere on that origin. A single same-origin advertised issuer needs no extra configuration. For an external or ambiguous issuer, explicitly set `Issuer` to the approved advertised URL.
- **Public clients:** Alloy can register a public client dynamically when the issuer supports it. Alternatively, set `ClientID` and the exact registered `RedirectURL`, for example `http://127.0.0.1:8765/oauth/callback`. Authorization requires advertised S256 PKCE. Confidential clients, client-ID metadata documents, and arbitrary discovery redirects are outside this flow.
- **Upstream policy:** Set `Scopes` when required. Optional `TokenEnv` names a server-only bearer override. Optional `IntrospectionURL` is an explicit-login status check for issuers that support public-client introspection. `IdentityFields` can pin upstream-supplied string fields on reauthorization; this is not OIDC identity verification.

The [alpha example](../examples/alpha/README.md#notion-hosted-mcp) configures Notion using this same API. Its `NOTION_MCP_TOKEN` override must be a dedicated MCP token, not an ordinary Notion integration token. See [OAuth mechanics](../docs/server.md#upstream-mcp-oauth) and the [API reference](../docs/sdk-reference/mcp.md#upstream-oauth) for credential and trust boundaries.

## Public HTTPS access

The server can explicitly enable an [MCP-only tunnel](../tunnel/README.md) with `srv.EnableTunnel(ngrok.Open)`. Native remote clients use the printed HTTPS MCP endpoint and an Alloy bearer credential; upstream credentials stay server-side. Provider and node-session routes are not exposed. This changes reachability, not connection-wide grants or tool permissions. Default startup and `node.MCP` remain local. A bound node uses `node.PublicMCP(ctx, name)` to discover a ready public endpoint and reuse its existing Alloy token; it fails if tunneling is unavailable and does not narrow that credential's grants.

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

For another native application, supply `connection.URL()` as its MCP Streamable HTTP endpoint and `Authorization: Bearer <Alloy client token>` through protected native configuration. This needs no Alloy SDK or node session in that application. The token retains all grants assigned to that client, so provision a dedicated client for each workload and do not log returned settings. Alloy does not modify application configuration for you. The current server is loopback-only; this does not enable remote machines or browser-origin clients.

## Boundaries

- Native message bodies are forwarded, not translated into Alloy APIs. Session IDs are replaced with client-bound opaque IDs; requests independently check grants, expiry, and revocation.
- Streamable HTTP supports JSON and SSE responses. Streams count against concurrency limits, have a configurable total deadline, and must be closed by callers. Revocation blocks subsequent HTTP exchanges but does not cut off already admitted streams.
- No stdio bridge, legacy HTTP+SSE, browser-origin MCP access, downstream OAuth server, catalog merging, per-tool grants, or request-triggered upstream login. Explicit integration-owned login is supported.
- `n.MCP` is an access check, not an upstream readiness check. Request/session limits and in-memory session expiry can require a native client to reconnect or initialize again.

See [server forwarding/session behavior](../docs/server.md#native-mcp-connection-gateway) and the [API reference](../docs/sdk-reference/mcp.md) before deploying an upstream connection.
