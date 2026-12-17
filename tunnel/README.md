# Explicit MCP tunnels

Alloy remains local by default. An explicitly enabled tunnel gives native remote MCP consumers an HTTPS endpoint while the server keeps the upstream credentials. It does not expose the provider gateway, node event routes, or optional node handshake, and it does not implement remote node enrollment.

## Enable ngrok

Install/configure the ngrok CLI separately. Alloy uses `ngrok` from `PATH`, its existing agent configuration, and optionally server-side `NGROK_AUTHTOKEN`. It does not install ngrok or initiate an account login.

```go
// Imports: "alloy/server", "alloy/tunnel/ngrok".
srv := server.New()
// Register MCP connections and explicitly grant clients access first.
if err := srv.EnableTunnel(ngrok.Open); err != nil {
    return err
}
return srv.Run(ctx)
```

For a custom executable location or startup deadline, use `(ngrok.Config{Executable: path, StartupTimeout: duration}).Open`. Zero values select `ngrok` and 30 seconds. Configuration is side-effect free; the process starts only during `Run`. A tunnel requires at least one registered MCP connection. Explicit login never starts a tunnel.

The alpha server supports:

```sh
cd examples/alpha/server
go run . -tunnel
```

It prints each published MCP endpoint, for example `https://assigned-host/v1/mcp/notion/http`, but never client or upstream credentials. Existing clients can continue using the local address. Ngrok account, network, and endpoint limits apply; the provider may assign or reuse a hostname. Alloy does not persist or promise a stable public URL.

## Use the endpoint

A native MCP client connects to the printed URL and sends `Authorization: Bearer <alloy-client-token>`. This is an Alloy client credential with an explicit `MCP` grant, not a Notion credential or ngrok agent credential. A bound node obtains public settings using `n.PublicMCP(ctx, "notion")`; no separate public-URL or MCP-token environment variables are needed. The returned token is the node's existing Alloy credential, with all its grants—not a narrowed delegated credential.

In node code, use `connection, err := n.PublicMCP(ctx, "notion")`, then `connection.URL()` and `connection.Token()` for native hosted MCP settings. This performs an authenticated grant check and fails when no tunnel is ready; it does not open an MCP session. In server-side composition code, wait for `srv.TunnelReady()` while also observing `Run`'s result/context, then obtain the exact endpoint with `srv.PublicMCPURL("notion")`. Consumers do not need to construct route paths.

For a provider supporting native hosted MCP, the OpenAI Go SDK can describe that connection directly:

```go
// Imports: "github.com/openai/openai-go/v3/packages/param",
//          "github.com/openai/openai-go/v3/responses".
tool := responses.ToolUnionParam{OfMcp: &responses.ToolMcpParam{
    ServerLabel:   "notion",
    ServerURL:     param.NewOpt(publicMCPEndpoint),
    Authorization: param.NewOpt(alloyMCPToken),
}}
```

This is request configuration, not a new Alloy execution interface. The hosted consumer receives the Alloy credential and contacts the tunnel; Alloy still supplies the upstream credential. Hosted MCP support, approvals, and model/account eligibility depend on the inference backend. The alpha [`mcp-call-codex-node` example](../examples/alpha/inference.md#run-codex-with-notion-mcp) uses OpenAI's Codex SDK to manage local MCP tool execution with the node's Alloy settings and needs no tunnel. The separate [`mcp-call-api-node`](../examples/alpha/inference.md#run-openai-api-with-hosted-notion-mcp) uses `node.PublicMCP` to test OpenAI-managed MCP through the tunnel. Both current examples use the server's OpenAI API key; ChatGPT browser login is disabled. Earlier plan-backed failures are recorded as historical observations in the [alpha validation notes](../examples/alpha/inference.md#run-codex-with-notion-mcp), not as current API-key behavior. This does not add server-enforced tool scoping.

`node.New` remains a local binding and `node.MCP` still returns its local endpoint. `node.PublicMCP` discovers public settings from that local server for a hosted consumer; it does not add a remote Alloy node lifecycle. Sharing its token with the inference backend shares every grant on that credential, including any provider grants; issue narrower clients separately when needed.

## Lifecycle

- `EnableTunnel(opener)` configures one tunnel before `Run` and performs no I/O; changes during an active login are rejected. Nil or repeated configuration is rejected.
- `Ready()` retains local-listener semantics. `TunnelReady()` closes when a valid HTTPS origin has been announced; also observe `Run`'s result or cancellation, because startup can fail.
- `TunnelURL()` returns the HTTPS origin after announcement. `PublicMCPURL(name)` returns a registered connection's complete native endpoint without constructing internal route paths. Both retain their last values after shutdown and are not liveness checks.
- Startup failure stops the local server. Unexpected tunnel failure stops the server rather than leaving an apparently healthy but unpublished service.
- Canceling `Run` closes the public ingress, cancels active exchanges, stops the owned ngrok process, and joins it. No unrelated ngrok process is stopped.
- Custom `tunnel.Opener` implementations must honor cancellation and return sessions with concurrent-safe, idempotent `Close` and blocking `Wait`. The server rejects origins containing credentials, paths, queries, or fragments and rejects non-HTTPS origins.

## Exposure boundary

The tunnel forwards to a separate loopback listener containing only MCP access checks and MCP HTTP routes. Health, provider, event, and node handshake routes are not mounted there. All MCP exchanges retain existing token, grant, revocation, session-isolation, and transport-limit checks. Browser-origin requests remain unsupported.

TLS terminates at the tunnel provider, which is part of the trust boundary and can observe traffic and Alloy bearer credentials. The final hop from the local agent to Alloy is loopback HTTP. Alloy launches ngrok with request inspection disabled and suppresses raw process diagnostics, but does not claim to disable provider-side logging or override all existing agent policies. Upstream MCP bodies/results are not scrubbed. Treat public URLs as discoverable; the URL itself is not authorization.

Grants remain connection-wide, not per-tool, per-model, or per-page. A tunnel is reachability, not a universal OAuth service, credential issuer, tool filter, or production remote-deployment architecture.

## Validation

Mock-process tests exercise startup deadlines, missing/invalid configuration, unexpected exit, concurrent close, cancellation, and cleanup without exposing raw provider diagnostics. Server tests exercise the native MCP SDK with JSON and SSE responses, connection grants/revocation, private-route exclusion, and cancellation of active streams.

A live ngrok CLI 3.36.1 run on 2026-11-30 published a temporary local echo MCP server through Alloy. Native protocol initialization, catalog discovery, and an echo tool call succeeded over the public HTTPS endpoint with SSE responses. Unauthorized requests were rejected, provider/node/health routes were absent, revocation was enforced, and the server/tunnel shut down cleanly. A separate streaming smoke test observed a frame before stream completion and propagated client cancellation to the local service. These tests used disposable credentials and echo content, not Notion workspace data. They do not establish hosted OpenAI/ChatGPT compatibility or Windows runtime behavior.
