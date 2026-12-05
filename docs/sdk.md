# SDK: current contracts

**Status: implemented local Go server/node SDK and experimental TypeScript node consumer, with proposed extensions marked separately.** This document describes current contracts and limitations, not production readiness. See [server design](server.md), [security proposals](security.md), and [runtime proposals](runtime.md).

## Scope and package ownership

- `alloy/server`: construct and run a local server, configure provider/MCP connections and client grants, manage upstream authentication, and own event storage and dispatch.
- `alloy/node`: resolve authorized provider, MCP, and harness settings, publish and handle durable events, and optionally maintain a handshake-only session.
- `alloy/harness`: named Codex/OpenCode profile options and the resolved provider and MCP connections. `alloy/harness/opencode` renders native OpenCode V2 configuration.
- `alloy/mcp`: typed Streamable HTTP configuration and native endpoint/client settings, not an MCP tool API. See [native usage](../mcp/README.md).
- `mcp.OAuth`: generic upstream MCP OAuth configuration with browser login, locked credential persistence, and refresh.
- `alloy/provider`: `Config`, authentication callbacks/helpers, and `Connection` settings; no universal inference API or model catalog.
- `alloy/provider/openai`, `alloy/provider/google`, `alloy/provider/anthropic`: server-side authentication integrations and native Go SDK configuration helpers.
- `alloy/tunnel` and `alloy/tunnel/ngrok`: explicit MCP-only HTTPS publication and an installed-ngrok CLI adapter; see [tunnel lifecycle and usage](../tunnel/README.md).
- `alloy/credentials`: opaque, locked credential records and a namespaced encrypted local store. Integration-specific login, refresh, identity, and entitlement rules are not part of this storage contract. See [credential storage](../credentials/README.md).
- `internal/` packages implement protocols, gateway enforcement, and storage internals; they are not public extension APIs.

Server authoring remains Go-only. The [TypeScript node SDK](../sdk/typescript/README.md) implements HTTP connection/profile resolution and durable events against the same Go server, with a runtime-neutral Web API core and explicit trusted fetch injection. It has no runtime dependencies, browser access, CLI binding reader or handshake-only session implementation. The [shared protocol snapshot](../sdk/protocol/README.md) has Go/TypeScript drift tests; it is not a new version negotiation mechanism or stability guarantee. Other repository experiments do not establish SDK support.

### Internal implementation boundaries

Public SDK packages own authoring contracts and assemble registrations; engines receive explicit, smaller internal settings rather than importing SDK facades. Internal packages are grouped by responsibility:

- `internal/mcp/auth`: upstream MCP OAuth discovery, explicit browser setup, and locked credential refresh. The public `mcp.OAuth` adapter maps its configuration into this engine.
- `internal/mcp/proxy` and `internal/mcp/wire`: MCP forwarding/session enforcement and shared route definitions.
- `internal/provider`: OpenAI's server-side account/login policy and legacy credential adapter. The public `provider/openai` package only maps options/login calls and configures the native SDK; it does not own credential files, cryptography, terminal input, or refresh execution.
- `internal/provider/proxy` and `internal/provider/wire`: native provider forwarding and route definitions. Provider and MCP forwarding stay separate because their protocol and security requirements differ.
- `internal/http`: shared outbound transports and native clients, destination restrictions, caller-header cleanup, bearer/API-key helpers, managed key lifecycle, bounded secret input, OIDC verification, and OAuth callback/exchange/refresh mechanics. These are files in one internal package, not new public SDK layers. Adapters retain discovery, issuer/account selection, scopes, and entitlement policy.
- `internal/tunnel/ngrok`: ngrok process startup announcements, cancellation, and cleanup, without public SDK dependencies.
- `internal/events` and `internal/events/wire`: SQLite event history, delivery state and leases, delivery notifications, and the private node/server event protocol.
- `internal/credentialstore`: encrypted files, keyring access, and locking; `internal/nodesession` owns the optional node handshake/session transport. Experiments remain under `internal/prototype`.

`server.AddMCP` and `server.AddProvider` translate public configs into forwarding-only configs; login/preflight hooks stay in server setup. Internal HTTP authentication and MCP OAuth consume the public credential contracts to support injected stores, but do not select the default backend. Official MCP SDK helpers remain valid internal implementation dependencies. `internal/architecture` tests guard these boundaries. Existing registration contracts, credential formats, and wire protocols remain unchanged; no public OAuth or generic HTTP client API is introduced.

### Shared authentication foundations

HTTP and HTTP-based authentication share `internal/http`; encrypted persistence stays in `internal/credentialstore`, behind the existing public `credentials` contract. The HTTP package never imports provider/MCP integrations, server authorization, or node execution.

- Provider and MCP proxies reuse transport defaults but keep their separate protocol engines, streaming limits, and authorization checks.
- Provider/MCP native clients and node access/session/event requests reuse the secret-free HTTP transport rather than declaring their own pools and connection defaults. Each client retains its own timeout/redirect policy; MCP native authentication remains bound to its exact endpoint. Shared transport does not share tokens or grants.
- OAuth adapters share state/host-checked, single-use loopback callbacks, S256 verifier exchange, and bounded refresh parsing. MCP still owns issuer/resource discovery and client registration; OpenAI selects the approved identity policy and enforces account continuity using shared signed OIDC verification.
- Refresh runs within the adapter's existing load/refresh/save lock. Rotated credentials are saved before releasing it. Missing refresh credentials and an HTTP 400 `invalid_grant` are terminal; outages, malformed responses, and other failures do not erase saved tokens. Normal traffic never initiates interactive login or automatically replays a rejected upstream request.
- `google.Managed(store)` and `anthropic.Managed(store)` use explicit persisted keys with no environment fallback. Their `LoginAPIKey(ctx, store, key)` helpers validate and save keys; `credentials.Delete` performs local logout. Existing zero-argument `Provider()` constructors retain their environment-key behavior. Google owns query-key and billing-header sanitization in both modes.
- CLI composition chooses stores and adapters and collects user input; it does not implement credential decoding or vendor request authentication. Harness profiles continue to compose connections, not own another login.

Device authorization, client-credentials acquisition, workload identity, signing, mTLS provisioning, third-party resource registration, and node CLI utility access are not implemented by this extraction. Future adapters can reuse the internal machinery without exposing OAuth mechanics as a user-facing SDK hierarchy.

## Server construction and lifetime

1. `server.New()` constructs an instance without sockets, goroutines, credential reads, or file writes.
2. `AddProvider`, `AddMCP`, and `AddClient` configure it before `Run`; configuration is rejected during login or after startup begins. Registering a connection grants no client access.
3. `Login(ctx, server.LoginOptions{Method: ...})` explicitly runs registered provider and MCP login callbacks sequentially before startup. `server.LoginOptions` aliases the existing `provider.LoginOptions`, preserving callers; MCP integrations receive their typed options with the selected method. Connections with no login callback use their credential check instead, surfacing any key/setup guidance it returns. Named failures are collected so later setup is attempted; cancellation stops the sequence. `CheckAuth(ctx)` runs available credential checks without opening a listener and reports all returned failures. Normal startup never launches browser login. Whether a valid login is reused or explicitly renewed belongs to the integration.
4. `Run(ctx)` checks configured provider/MCP authentication, binds `127.0.0.1` on an available port, and blocks until cancellation or serving failure. It closes sessions/listener and releases gateway idle connections during shutdown. Startup, serving, and shutdown failures are returned; ordinary cancellation returns nil when cleanup succeeds.
5. A server instance runs once, including failed or canceled startup. A subsequent `Run` returns `server.ErrAlreadyRun`.

`Ready()` closes once the listener is bound and serving is starting. It never closes on startup failure and stays closed after shutdown; observe the run result or context as well. `Addr()` is empty before binding and retains the last bound address afterward, so neither accessor is a continuing health check.

The default local listener exposes a health check, node sessions, built-in event routes, and registered provider/MCP routes. Explicit `EnableTunnel` can additionally publish only MCP routes through a separate loopback ingress. The SDK listener has no administrative HTTP endpoints, durable client registry, workload runner, or configurable remote listener. The [CLI-managed server](cli.md#implemented-personal-local-servers) has a separate protected lifecycle-control listener. Internal route paths are not public authoring APIs; use SDK connection settings for native tools and the node SDK for events.

`srv.EnableLocalAccess(protectedToken)` explicitly enables full same-user authority instead of per-node grants; it must be configured before startup and cannot be combined with public tunneling. The CLI manages this credential in private user-owned storage. `node.Config{ServerName: "teralith", Name: "worker"}` resolves that protected binding without manual registration; it cannot be combined with explicit URL/token fields. This is not remote or container enrollment. SDK-authored servers retain scoped authorization by default. In this opt-in mode, event producer/inbox ownership uses the node name within the trusted OS-user boundary, not a scoped client registration. `srv.ConnectedNodes()` snapshots live handshakes, not all SDK consumers or declared workloads.

`node.Definition{Name: ..., Run: &node.RunDefinition{Command: []string{...}}}` describes portable project metadata. `Run` is optional. `node.LoadDefinition(path)` reads a bounded single-document YAML file, accepting a string `name` and optional `run.command` string argument list. It validates node names and launch arguments, rejects unknown fields (including server bindings), opens no connection, grants no authority, and executes no code. CLI scaffolds read their `node.yaml` through this helper; ordinary SDK applications are not required to use a manifest. `node run` supplies server selection at launch, outside the definition. See [local node project commands](cli.md#local-node-projects-and-yaml-definitions).

The CLI's node-first project registry and server selection are application behavior, not new implicit discovery in `node.New`. `alloy node create` needs no server; `alloy node run` chooses an unambiguous project registration or the sole configured server for an unattached project. Explicit `--server` and runtime environment bindings remain outside YAML. CLI inspection groups provider/MCP/profile resources without resolving usable authority; its versioned JSON envelope is an application output format, not a change to SDK wire protocols. See [CLI automation](cli.md#json-and-automation).

## Durable events between Go nodes

A node publishes and subscribes through the SDK. The Alloy server authenticates each operation, stores accepted events and matching deliveries, and dispatches pending work to listening nodes. The routes are built into the loopback listener. Server authors grant access through `server.Client.Events.Publish` and `server.Client.Events.Subscribe`, each a list of exact subjects; no event feature registration is required. Anonymous nodes, browser-origin requests, and the MCP tunnel cannot access this protocol.

- **Publish:** `n.Publish(ctx, subject, payload)` returns an event ID after Alloy commits the JSON event and each matching delivery together. Payloads are limited to 512 KiB after encoding. The sender ID comes from the authenticated client binding, not the node's display name. Publishing with the handler context on the same node carries correlation and causation metadata.
- **Subscribe:** `n.Subscribe(ctx, name, subject)` creates or reopens a durable subscription under the authenticated client name. Use stable names across restarts and token rotations. A subscription's subject cannot be changed in place. Events published before creation stay in history without becoming part of its backlog. Events published after creation are held even while the subscriber is offline.
- **Listen:** `subscription.Run(ctx, handler)` uses long-polling HTTP under the hood and runs the Go function in the node's process. It is independent of `Node.Run`. The application owns cancellation and reconnects or reports errors when `subscription.Run` returns. Alloy issues at most one active five-minute lease per subscription. Success acknowledges the delivery; errors or panics retry after one second and then two seconds, with the third failure retained in the store. Lost leases are eligible for redelivery after expiry or server restart. The same event ID can be delivered more than once; publishing a follow-up and acknowledging the input are separate operations.
- **Server activity:** the database keeps event history, including payloads and events without subscribers, separately from the current status and attempt count for each delivery. There is no automatic pruning. Keep secrets out of payloads.
- **Optional route logging:** `srv.SetEventLogger(logger, subjects...)` logs accepted event IDs and subjects only for explicitly selected subjects; payloads are never logged. The caller owns the destination. Logging happens after the SQLite commit and is best-effort; the file is not a delivery or acknowledgement journal.

The database defaults to `alloy/events/events.sqlite` under the OS user config directory and opens on first use. `srv.SetEventStorePath(path)` before `Run` selects an alternative database and opens it at startup. Use a local filesystem and one running server per database. See [the Go node workflow](node.md#publish-and-subscribe-to-events) for the node-side API. Embedded transport adapters, SSE, typed schema discovery, and managed execution remain proposals.

The SDK does not enumerate available subjects or validate application payload schemas. See [proposed authenticated discovery](architecture.md#proposed-authenticated-discovery) and the [proposed node API names](node.md#proposed-send-and-onreceive).

## Node configuration and optional session

`node.New(node.Config{Name, ServerURL, ClientToken})` validates configuration without connecting or starting processes:

- `ServerURL` must be HTTP with a literal loopback IP and explicit valid port, without user credentials, non-root path, query, or fragment. The exact `host.docker.internal` hostname is also accepted for Docker containers reaching their host's loopback server. Other remote URLs and hostnames are rejected.
- `Name` is descriptive metadata, not identity, a unique registration, or authority.
- An empty `ClientToken` permits only an anonymous handshake. A supplied token must authenticate against the server's client registry.

`Run(ctx)` opens an outbound internal WebSocket session, completes a versioned handshake, and waits for cancellation or disconnection. It does not listen on a port, dispatch application handlers, or automatically reconnect. Each instance runs at most once; subsequent runs return `node.ErrAlreadyRun`. Caller cancellation stops normally; connection, handshake, and unexpected disconnection errors are returned.

Node `Ready()` closes after the handshake succeeds, stays closed after disconnection, and remains open on startup failure. Handshake success does not prove server identity or provider access. Applications own their dependencies, processes, and launch/supervision policy.

## Provider access and request path

```mermaid
sequenceDiagram
    participant N as Node / native SDK
    participant S as Alloy server
    participant P as Provider API
    N->>S: Access check (Alloy token + connection name)
    S-->>N: Allowed or denied
    Note over N: Construct gateway settings locally
    N->>S: Native request + Alloy token
    Note over S: Check grant, expiry and revocation, then apply upstream auth
    S->>P: Native request + server-owned credential
    P-->>S: Native response / stream
    S-->>N: Native response / stream
```

`n.Provider(ctx, name)` makes a separate authenticated HTTP access check with a five-second client timeout. It does not need `n.Run()` or use the WebSocket session. An authorized check returns settings constructed on the node:

- `BaseURL()`: the selected connection's Alloy gateway URL, not the upstream URL.
- `Token()`: the node's existing Alloy token, not the upstream credential or a newly narrowed provider-specific token.
- `HTTPClient()`: a client with no environment proxy, rejected redirects, and a one-minute total request timeout.

`provider.NewConnection` only packages settings; it does not authorize or verify access. Every gateway request independently rechecks authorization, including requests made with previously obtained settings.

Example inside a Go application, with an already configured node `n` and caller context `ctx`:

```go
connection, err := n.Provider(ctx, "openai")
if err != nil {
    return err
}
client := openai.Client(connection) // import "alloy/provider/openai"
// client is the native OpenAI Go SDK; use its supported APIs directly.
```

The node runs application code and native SDKs; the provider runs the model. Alloy is the gateway, not the model execution host. All provider requests and returned content pass through the server, which can observe that content and is an availability and bandwidth dependency. No direct-to-provider bypass, offline provider access, or automatic routing optimization is supplied.

## Authorization and credential boundaries

- `server.Client` binds a unique name and token to approved `Providers`, `MCP` connections, `HarnessProfiles`, and `Events` subject grants, with optional `ExpiresAt`. A harness profile grant does not grant its dependencies. Event send/receive authority is checked separately. Tokens must contain 32–4096 printable non-whitespace ASCII characters; operators must generate them randomly and provision them securely.
- The registry stores SHA-256 token hashes in memory. Grants are provider-wide: all supported HTTP operations beneath that connection's fixed upstream base URL, not only inference.
- Zero expiry lasts until revocation or process exit. `RevokeClient(name)` prevents subsequent authenticated session admissions and provider, MCP, and event operations, but does not cancel already admitted work, end an already admitted SSE stream, or disconnect an existing handshake-only session. An event long poll rechecks authorization after waiting before it attempts to claim a delivery.
- A connection's token retains all the client's grants. Selecting one connection does not narrow the token. Treat `Token()` as usable authority, avoid logs/arguments/source files, and do not reuse tokens across servers.
- No model/operation allowlists, spending/concurrency quotas, automatic token issuance/renewal, or delegation authority are implemented.
- Browser-origin node, provider, MCP, and event requests are rejected. Loopback is not authentication or hostile-code isolation; same-user processes may steal credentials. Verified remote server identity and TLS are not implemented by this transport.

Upstream credentials remain server-side during gateway authentication, but native response bodies are not scrubbed for secrets an upstream itself returns. Trusted server code and the server's OS principal remain within the trust boundary.

## Native HTTP gateway behavior

Each registration supplies a fixed `BaseURL` and trusted concurrent-safe `Auth` callback. HTTPS is required, except explicitly configured literal-loopback HTTP upstreams. Optional `CheckAuth` and `Login` callbacks belong to the integration, not a common inference protocol.

The gateway:

1. Checks client authority, rejects unsupported paths/transports, and buffers the complete request body within its configured size limit.
2. Forwards to the configured upstream, removing Alloy/caller authentication, cookies, forwarding identity, and common API-key headers before applying server-side authentication. Integration-specific query/header constraints belong in the authenticator.
3. Preserves native request/response bodies, query parameters subject to integration policy, and supported status/errors. It immediately flushes streamed response output rather than waiting for the entire response.
4. Rejects upstream redirects; removes response cookies and authentication challenges. Authenticator/transport failures return a sanitized gateway error rather than exposing internal error text.

Limits and exclusions:

- `MaxRequestBytes` defaults to 1 MiB; `Timeout` defaults to one minute for the entire request, including streamed output. Both are configurable per registration.
- Native clients have their own deadlines. Raising the gateway timeout does not raise `Connection.HTTPClient()`'s one-minute timeout; callers needing longer requests must configure their native client too.
- Request uploads are buffered, not streamed upstream. HTTP response streaming is supported; CONNECT, protocol upgrades/WebSockets, redirects, and traversal-style paths are not.
- The gateway adds a hop, authorization work, and forwarding/buffering overhead. No latency benchmark or performance guarantee has been established. Remote placement is future work, not measured current behavior.
- Native API preservation does not guarantee every SDK service, upload, transport, or future feature works. Provider credentials must permit each requested operation; the gateway does not rewrite requests to satisfy account-specific contracts.

## First-party integration support

- **OpenAI:** managed explicit browser login for eligible ChatGPT-plan usage or hidden API-key entry; saved credentials take precedence over server-side `OPENAI_API_KEY`. The helper returns the native OpenAI Go SDK with the Alloy endpoint/token, no SDK retries, and cleared organization/project defaults. Account-login eligibility and API-key entitlements differ. See [setup and validation limits](server.md#openai-login-and-the-minimal-example).
- **Google:** Gemini Developer API with server-side `GOOGLE_API_KEY`, then `GEMINI_API_KEY`; native Gen AI Go SDK with explicit `v1beta` backend settings. No Vertex AI, Gemini Live, browser login, or managed key persistence. The authenticator removes caller query credentials and user-project selection.
- **Anthropic:** server-side `ANTHROPIC_API_KEY`; native Anthropic Go SDK without inherited environment defaults. No Claude subscription login or managed key persistence.

Google/Anthropic preflight checks local key configuration, not remote validity or entitlement. Their demonstrated Models/Messages calls disable retries. See [provider integrations](../provider/README.md) for tested paths and native examples. Callers own native request cancellation, stream cleanup, and application retry decisions; a `Connection` has no background lifecycle.

Custom integrations use public `provider.Config`, `provider.APIKey`/`BearerToken`, or their own authentication/setup callbacks. Provider names identify configured connections/accounts, not interchangeable vendor credentials. GitHub and AWS integrations are not implemented by these helpers; service-specific signing, credential exchange, and compatibility need separate integrations.

## Native MCP connection gateway

`srv.AddMCP(name, mcp.Config{URL, Auth, ...})` registers one fixed upstream **Streamable HTTP endpoint**, whether already hosted remotely (including Vercel) or running on a local loopback HTTP service. Alloy forwards to it; it does not deploy or own that upstream process. `server.Client.MCP` explicitly grants connection-wide access. Distinct account connections use distinct registration names; registrations do not merge catalogs, rename tools, or imply client access. HTTPS is required except for literal-loopback HTTP. An explicit concurrency-safe `Auth` callback owns upstream authentication, including supported refresh; use a no-op callback only for an intentionally unauthenticated upstream. Optional `CheckAuth` participates in startup preflight, and optional typed `Login` participates in explicit server setup. Use `mcp.OAuth` to supply reusable upstream authentication callbacks without implementing OAuth in the application. There is no downstream OAuth authorization server.

`n.MCP(ctx, name)` checks authorization independently of `n.Run`, using a five-second access-check timeout, and returns `mcp.Connection`:

- `URL()` is the Alloy Streamable HTTP endpoint, not the upstream URL.
- `Token()` is the existing Alloy client credential, retaining all its grants, not a newly narrowed token or upstream credential.
- `HTTPClient()` adds that credential only to the exact configured endpoint, rejects redirects and environment proxies, and has no total timeout truncating SSE. Native clients and callers own cancellation, reconnection, and stream cleanup.

Local MCP clients and hosted MCP consumers use different endpoint discovery paths; both are authorized by the node's existing Alloy client token. In either case, Alloy validates the token's grant and forwards the request to the configured upstream with server-owned credentials. The upstream MCP server—not Alloy or the inference provider—executes its tools.

```mermaid
flowchart LR
    subgraph local[Local MCP execution]
        C[Harness on node] -->|node.MCP: local Alloy URL + token| G[Alloy MCP gateway]
        C -->|inference through Alloy| P[Alloy provider gateway]
    end
    G --> U[Upstream MCP server executes tools]
    P --> I[Inference provider]

    subgraph hosted[Hosted MCP execution]
        H[Hosted inference API] -->|node.PublicMCP: HTTPS URL + same token| T[Alloy MCP tunnel]
        H -->|inference through Alloy| A[Alloy API provider gateway]
    end
    T --> U
    A --> J[Inference provider]
```

The access check is **not** an upstream probe, protocol initialization, readiness/liveness assertion, or capability catalog. It reveals no upstream credential. Existing applications, harnesses, and agent UIs may instead use their native MCP settings with the supplied URL and Alloy bearer token; no node session or Alloy tool invocation API is required. Clients must support custom bearer authentication; browser-origin requests and OAuth-only client onboarding are not supported.

### Protocol and session behavior

- Forward native POST, GET, and DELETE exchanges to the exact configured endpoint. Preserve JSON-RPC bodies, JSON/SSE responses, request/notification IDs, capability negotiation, protocol-version headers, and SSE event IDs/`Last-Event-ID`. Forward `Accept`, `Content-Type`, `Content-Encoding`, and native `Mcp-Method`, `Mcp-Name`, and `Mcp-Param-*` headers required by newer MCP revisions; arbitrary caller headers, cookies, forwarding identity, query parameters, and credentials are not forwarded. Configured endpoint queries are also rejected. Custom header requirements belong in trusted server `Auth` code. HTTP trailers are unsupported and stripped.
- There is no MCP method catalog in Alloy: tools, resources, prompts, notifications, cancellation, server-to-client requests, and extensions can traverse the supported transport without wrappers or method-specific dispatch. Upstream and downstream peers still determine which protocol features work. Message contents and resource/elicitation URLs are not rewritten. Do not assume URI access, OAuth consent, or external browser flows are automatically brokered.
- Replace upstream `Mcp-Session-Id` values with random gateway IDs bound to the authenticated client and named connection. Another client cannot reuse that ID, and clients cannot submit upstream IDs directly. Unknown, cross-client, expired, or upstream-invalidated sessions return 404. An upstream session ID change mid-session fails closed. Successful DELETE removes the local mapping; an upstream 404 also removes it.
- Sessionless upstreams remain sessionless. Protocol initialization and validation belong to upstream, not Alloy. Session mappings and client grants are in memory and disappear on restart. Expiring a mapping does not issue upstream DELETE; upstream servers must own abandoned-session cleanup. Outstanding requests can finish after mapping expiry.
- Immediately flush streams and propagate client cancellation/server shutdown to the upstream request. Native MCP cancellation notifications are forwarded like any other body; Alloy does not synthesize them or guarantee that canceling HTTP cancels upstream work.
- Reject redirects, upgrades, downstream queries, and invalid session headers. Strip upstream cookies, authentication challenges, and non-transport response headers. Upstream 401 becomes a sanitized 502 rather than prompting the client to log into upstream through Alloy. Other native error responses are preserved. Gateway/auth callback failures are sanitized; native bodies are not secret-scrubbed.

### Limits and compatibility evidence

Defaults per named connection: `MaxRequestBytes` 1 MiB buffered before forwarding, `Timeout` five minutes per HTTP exchange including streams, `MaxConcurrentRequests` 64 including GET/SSE, `MaxSessions` 1024 mappings, and `SessionTTL` 30 minutes from mapping creation (not sliding idle expiry). Negative limits are rejected. Sessionless requests temporarily reserve mapping capacity while admitted, so a full session table also rejects new sessionless traffic. Capacity exhaustion returns 503 without automatic retries. Sessions must reinitialize after expiry; reconnection/resumption is native-client behavior, not durable gateway replay.

Grant expiry/revocation is rechecked on **every new HTTP exchange**, even within an existing session. Already admitted calls and streams are not forcibly canceled; connection-wide access includes future upstream tools and features. There are no per-tool grants, output-size caps, fairness/rate/spending quotas, or resource-content filtering. Use a restricted upstream/account or separate connection when narrower authority is required. The gateway server sees all MCP content and remains a bandwidth/availability dependency.

Tests exercise the official Go MCP SDK end-to-end with JSON and SSE responses against stateless upstreams, stateful protocol `2025-11-25`, and explicit protocol `2026-07-28`: initialization/discovery, native tools/calls, prompts, resources, dynamic tool catalogs, and revocation. A native URL-elicitation request/decline also exercises bidirectional traffic with the stateful protocol; no external browser is opened. Transport tests exercise session ownership/deletion/expiry, opaque extension forwarding, streaming/cancellation, admission limits, and credential/header/trailer separation. This does not establish universal harness compatibility or validate every sampling, elicitation, task, or resumption workflow.

**Not implemented:** server-local stdio process ownership/bridging, local stdio helpers for clients, legacy HTTP+SSE transport, browser/CORS access, downstream OAuth discovery/authorization, automatic tool configuration, an administrative Alloy MCP server, or a common capability registry/discovery API. These require separate explicit slices; the old tools-only prototype is not the public gateway.

### Explicit HTTPS exposure

`srv.EnableTunnel(ngrok.Open)` from `alloy/tunnel/ngrok` opts into publishing native MCP access checks and HTTP routes. It must be configured before `Run` (not during an active login), performs no I/O at configuration time, and requires at least one registered MCP connection at startup. Normal credential preflight still runs before listeners or the tunnel are opened. The installed ngrok CLI and its account configuration are operator-owned.

`Ready()` and `Addr()` retain local-listener meanings. `TunnelReady()` closes after a valid HTTPS origin is announced; also observe `Run`'s result/context for startup failure. `TunnelURL()` retains that origin after shutdown, not ongoing liveness; `PublicMCPURL(name)` returns a registered connection's complete native endpoint. Public endpoints require an explicitly granted Alloy bearer credential. `node.MCP` continues returning local settings. `node.PublicMCP(ctx, name)` discovers the published HTTPS endpoint through an authenticated grant check and returns it with the node's existing Alloy token. It fails if no tunnel is ready and does not create a narrowed token.

The ingress excludes provider routes, health, and node sessions. Startup failure or unexpected tunnel exit stops both transports; cancellation closes active tunnel exchanges and reaps the owned process. No implicit installation, login, public token issuance, per-tool filtering, or remote node enrollment is added. TLS terminates at the tunnel provider, which can observe traffic; upstream credentials remain on Alloy's outgoing upstream hop. See [the tunnel guide](../tunnel/README.md) for provider contracts, examples, and hosted-model compatibility limits.

### Upstream MCP OAuth

`mcp.OAuth(mcp.OAuthConfig{URL: endpoint, Store: store})` returns an ordinary `mcp.Config` for `AddMCP`. Construction validates configuration without reading credentials or contacting the network. Use an independent `credentials.Store` record per resource and account. Provider authentication is separate.

Explicit login discovers protected-resource and authorization-server metadata. Issuer discovery tries path-inserted OAuth metadata, path-inserted OpenID configuration, and then issuer-path-appended OpenID configuration when a preceding document is absent. By default it accepts one advertised same-origin issuer; set `Issuer` to approve a different advertised issuer explicitly. A metadata URL override must remain on the resource origin; token, registration, and authorization endpoints must remain on the issuer origin. The client rejects redirects and environment proxies. The OAuth flow supports public-client dynamic registration or a configured public client ID and fixed loopback redirect, and uses S256 PKCE, random state, a one-use host-checked local callback, issuer validation, and a five-minute login deadline. The browser URL is printed and automatic opening is attempted on the server machine.

Dynamic registration is persisted before consent and retains the exact callback URL for reuse. Records are bound to the resource and validated against configured issuer, client and scope settings; incompatible records are not overwritten. Startup and requests load or refresh tokens using the store lock and save rotations before using them. Omitted token lifetime remains unspecified; explicit nonpositive or excessive lifetimes (over 366 days) are rejected rather than treated as non-expiring. A terminal `invalid_grant` clears the dead token; explicit login is required to recover. There is no request-triggered browser login or automatic replay of MCP operations. An optional introspection check during explicit login can detect an inactive unexpired token. Optional upstream identity fields are assertions, not verified OIDC identities.

Notion is configuration in the [alpha example](../examples/alpha/README.md#notion-hosted-mcp), including its scope, introspection endpoint, optional identity fields, and dedicated MCP-token environment override. Existing alpha OAuth records from the old vendor package are left in their original namespace; the new resource-bound format requires a fresh explicit login. The [earlier live run](../examples/alpha/inference.md#live-validation-2026-11-29) exercised the previous Notion-specific implementation. The generic flow is covered by mock OAuth tests for same-origin dynamic registration and a pre-registered public client with a separate issuer.

## Harness profiles

Register the provider and any MCP dependencies, then call `srv.AddHarnessProfile(name, harness.Profile{...})` before `Run`. Set exactly one of `Codex` or `OpenCode`; the profile stores a snapshot of the options and references to existing registrations. Registration does not grant access.

```go
err := srv.AddHarnessProfile("notes", harness.Profile{
    Provider: "openai",
    MCP:      []string{"notion"},
    Codex:    &harness.CodexOptions{Model: "gpt-6-luna", SandboxMode: "read-only"},
})
```

Grant the client `HarnessProfiles: []string{"notes"}` alongside the separate provider and MCP grants. The node uses `n.HarnessProfile(ctx, "notes")` without calling `n.Run`. Alloy checks the profile and every dependency in one request; any missing grant denies resolution. The result contains native connection settings with the node's existing Alloy credential. The endpoints continue to enforce their own grants and revocation. Profile responses do not carry credentials, and resolution does not start a process, probe upstreams, or select a workspace or thread.

- **Codex:** the profile supplies native defaults for the local Codex SDK. The [alpha runner](../examples/alpha/inference.md#run-codex-with-notion-mcp) shows how to configure native Responses and local MCP endpoints. Use MCP registration names without dots in Codex profiles.
- **OpenCode V2:** set an upstream model ID and the provider protocol (OpenAI-compatible Chat Completions or Responses). The [alpha OpenCode node](../examples/alpha/events.md#run-the-codexopencode-event-relay) resolves its server-side profile, renders native project JSON with `opencode.Config`, and launches OpenCode itself. The config references the Alloy credential by environment variable.

## Agent-invoked event tools

Today, application code calls `Publish` and `Subscribe`; a harness does not receive event delivery as an LLM tool. A future SDK integration could expose authorized publish/receive operations as tools that an agent can invoke, while keeping event storage, subject grants, delivery, and lineage in Alloy. This is an exploration, not an implemented API: tool semantics, durable subscription ownership, acknowledgment behavior, and how agent-level tool policy composes with client grants need design.

## Harness configuration and support proposal

**Status: local Codex and OpenCode profile resolution is implemented.** A harness runs on its chosen machine and retains its own agent loop, workspace, tools, approvals, and sandbox. Managed workspaces, optional stores for native session state, and connection settings for remotely hosted harnesses are separate proposals. A profile supplies defaults; it is not an enforcement boundary for a node-owned process.

Further adapters to assess are **Claude Code, Pi, Grok Agent, and Antigravity**. Their native options, supported transports, and account requirements remain open. Resource exposure remains explicit and profile resolution does not transfer upstream secrets.

### OpenCode remote pairing proposal

OpenCode's server/client architecture is a candidate for a centrally configured harness instance: Alloy could supply configuration and launch instructions for an OpenCode server on the Alloy machine or another selected machine, and local OpenCode terminal/GUI clients could pair with that server remotely. The server-side OpenCode instance would use Alloy-registered resources, including an Alloy provider connection for inference and configured MCP connections/tools. The OpenCode server would retain the provider's Alloy connection/token; paired local clients would not receive the upstream OpenAI credential.

This is a configuration-and-launch direction, not a commitment for Alloy to supervise the OpenCode process. Alloy is expected primarily to provide configuration and launch details. Remote pairing, required OpenCode authentication/configuration, resource setup, and compatibility with Alloy's gateway must be validated. In particular, a shared harness credential means Alloy sees the OpenCode server as the provider client; Alloy must determine how to restrict resource use for individual paired clients at the OpenCode access boundary or through verified identity propagation. Provider grants alone do not provide per-client restrictions inside a shared harness session.

### Other harnesses

For Pi, Codex, and Claude Code, the current direction is to configure the harness on the node with Alloy-provided provider, MCP, and other applicable resource settings, so users can operate the harness in its normal environment. This is not yet a claim that each supports remote pairing or that every resource/configuration option is compatible. Assess each harness's supported configuration, authentication, remote/session model, and ability to restrict resource access before defining an adapter or promising support. Local harness tools and workspace access remain local to the machine running the harness unless an explicit, separately authorized mechanism is designed.

| Harness     | Proposal to assess                                                                                   | Current status                                                                                       |
| ----------- | ---------------------------------------------------------------------------------------------------- | ---------------------------------------------------------------------------------------------------- |
| OpenCode    | Alloy-provisioned configuration for an explicitly launched instance; later, native remote pairing.   | Local profile rendering is implemented; remote pairing and its authorization are open.               |
| Pi          | Configure its provider/MCP and other resource settings on the node; user operates Pi normally there. | Not implemented or validated; remote sharing model is open.                                          |
| Codex       | Configure Alloy resources for the node-side harness where its supported interfaces permit.           | Local profile resolution is implemented; CLI/app modes and broader compatibility remain open.        |
| Claude Code | Configure Alloy resources for the node-side harness where its supported interfaces permit.           | Not implemented or validated; supported configuration and remote access need separate investigation. |

OpenAI's `@openai/codex-sdk` is a harness SDK, distinct from the native OpenAI inference SDK supported above. The [local alpha runner](../examples/alpha/inference.md#codex-sdk-validation-2026-11-30) exercised Alloy-backed ChatGPT-plan inference and local Notion MCP through the current Go SDK. Broader SDK, CLI, and app support still requires verifying endpoint selection, authentication, transports, entitlements, request size, and stream deadlines. The earlier Codex prototype remains separate evidence.

### Experimental TypeScript node SDK

The [TypeScript package](../sdk/typescript/README.md) resolves provider/MCP/public-MCP connections and harness profiles, publishes events, and runs durable subscription handlers. It uses the shared [protocol snapshot and fixtures](../sdk/protocol/README.md); no Go wire routes or event semantics are changed. Handler follow-ups use explicit `EventContext.publish` to preserve lineage without runtime-specific async-local storage. Exceptions fail, caller cancellation releases, and success acknowledges. Applications still own payload validation, idempotency and supervision.

The account-free integration suite runs unchanged on Node 22.23.3, Bun 1.4.5 and Deno 2.9.6 against a temporary Go server, including native OpenAI/MCP JavaScript SDKs against fixtures, grants, revocation, retries, cancellation, durable inboxes and Go→TypeScript→Go lineage. The [Codex relay](../examples/alpha/events.md#run-the-codexopencode-event-relay) now uses that client and invokes Codex in its own JavaScript process, without a Go launcher; the OpenCode relay remains Go. The native harness relay's container smoke fixture is separate from live provider/Notion validation. The core requires a trusted fetch implementation because Web APIs cannot portably disable runtime proxies; see its security notes. CLI-managed same-user access and the [future remote credential-issuance workflow](cli.md#proposed-interactive-key-issuance) are independent of the SDK language and not added to this client.

### Future helper capability delivery

A future helper server may help make Alloy-configured capabilities available on another machine for these harnesses. That work is explicitly deferred: helper placement, enrollment, identity, transport, credential delivery, and per-resource authorization are not designed or implemented by this proposal. A helper must not copy an upstream provider secret or silently turn resource access into host-execution authority. See [proposed SSH-assisted enrollment](runtime.md#proposed-ssh-assisted-helper-enrollment) for the earlier enrollment direction; it does not yet define harness capability delivery.

Generic harness composition remains [proposed design](server.md#harness-options-compose-approved-capabilities). A provider grant does not authorize host execution or relocate files/tools to the server.

## Explicitly outside the current product slice

Interactive `alloy key-gen`, server-issued workload credentials, delegation policies, persistent machine identities, SSH provisioning, helpers, remote enrollment/TLS, OIDC workload exchange, general capability registries/resource APIs, remote or browser event delivery, managed execution, and SDKs beyond Go and the experimental TypeScript node client are not implemented here. Existing credential storage is a local building block, not an administrative vault service or client-token issuance system.

See [proposed key issuance](security.md#proposed-interactive-key-issuance-and-delegation) and [proposed SSH-assisted enrollment](runtime.md#proposed-ssh-assisted-helper-enrollment) for the selected direction and remaining open details.
