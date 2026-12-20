# SDK reference

The [SDK guide](../sdk.md) explains how the parts fit together. For setup and examples, see [Go servers](../../server/README.md), [Go nodes](../../node/README.md), [experimental TypeScript nodes](../../sdk/typescript/README.md) and [experimental CLI definitions](../../cmd/alloy/README.md#advanced-definition-editing).

## Go server

- [Construction and options](server.md#construction-and-lifecycle) · [Registration and grants](server.md#registration-and-grants) · [Listener lifecycle](server.md#running-the-server)
- [Authentication declarations](authentication.md) · [Credential stores](credentials.md) · [Setup and inspection](server.md#explicit-authentication)

## Choose a connection

- **[HTTP service](service.md)** — `AddHTTP` → `Client.HTTP` → `Node.HTTP`. Use the authenticated `http.Client` under the returned base URL.
- **[Inference provider](providers.md)** — `AddProvider` → `Client.Providers` → `Node.Provider`. Use a native SDK adapter or configure its endpoint and token yourself.
- **[Streamable HTTP MCP](mcp.md)** — `AddMCP` → `Client.MCP` → `Node.MCP`. Open a native session with `mcp.Connect`. An optional [tunnel](tunnel.md) also enables `Node.PublicMCP`.
- **[Harness profile](harness.md)** — `AddHarnessProfile` → `Client.HarnessProfiles` → `Node.HarnessProfile`. Grant each dependency as well. The caller starts the harness.

Resolution returns Alloy settings. The server rechecks access on each exchange and applies upstream credentials itself. See [request processing](../server.md#shared-http-gateway) for routing, capacity and streaming.

## Consume resources and events

- [Go node](node.md): explicit and same-user connections, [durable subscriptions](node.md#durable-events), project metadata and optional handshake sessions.
- [TypeScript node](typescript.md) (experimental): HTTP services, providers, MCP, profiles and events with a caller-supplied `fetch`. Named same-user discovery, persistent handshake sessions and server embedding are Go-only.

## Look up a contract

- [Request policy and verification](service.md#request-policy-and-verification) · [Auth states and errors](authentication.md#setup-status-and-errors) · [OAuth policy](authentication.md#oauth-policy)
- [Custom Go drivers](authentication.md#trusted-driver-dependency) · [Record locking and deletion](credentials.md#store-and-record) · [Event storage](server.md#event-storage-and-logging)

Go signatures use the module path `alloy`. Use `go doc -all alloy/server` from the repository root, substituting the package you need. The [TypeScript entry point](../../sdk/typescript/src/index.ts) defines the ESM exports. Examples omit unrelated fields, tags and imports. Internal packages are private implementation details.
