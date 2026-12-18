# Native MCP connections

Register an existing Streamable HTTP endpoint and let authorized clients use its tools, prompts and resources through their ordinary MCP SDK. The server holds upstream credentials. The client authenticates to Alloy with its own token. A grant covers the **entire connection**, including tools added later.

## Choose upstream authentication

Set `mcp.Config.Auth` in Go. In a [JSON definition](../docs/server.md#json-first-server-definition), a URL-only MCP resource selects native negotiation.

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

- **Discovery:** Alloy reads path-based protected-resource metadata and verifies the resource URL. Set `ResourceMetadataURL` if metadata lives elsewhere on that origin. A single same-origin advertised issuer needs no extra configuration. For an external or ambiguous issuer, explicitly set `Issuer` to the approved advertised URL.
- **Public clients:** Alloy can register a public client dynamically when the issuer supports it. Alternatively, set `ClientID` and the exact registered `RedirectURL`, for example `http://127.0.0.1:8765/oauth/callback`. Authorization requires advertised S256 PKCE. Confidential clients, client-ID metadata documents, and arbitrary discovery redirects are outside this flow.
- **Upstream policy:** Set `Scopes` when required. Optional `IntrospectionURL` is an explicit-login status check for issuers that support public-client introspection. `IdentityFields` can pin upstream-supplied string fields on reauthorization; this is not OIDC identity verification. A fixed bearer key is a separate explicit API-key declaration, never an implicit OAuth fallback.

The [alpha example](../examples/alpha/README.md#notion-hosted-mcp) configures Notion using this same API. See [OAuth mechanics](../docs/server.md#upstream-mcp-oauth) and the [API reference](../docs/sdk-reference/mcp.md#upstream-oauth) for credential and trust boundaries.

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
