# SDK: current Go contracts

**Status: implemented local SDK slice, reviewed 2026-11-29.** This document describes the current public contracts and limitations, not a production-readiness claim. Proposed CLI issuance, delegated enrollment, remote helpers, and harness composition are not implemented here. See [server design](server.md), [security proposals](security.md), and [runtime proposals](runtime.md).

## Scope and package ownership

- `alloy/server`: construct/run a local server, register provider/MCP connections and clients, check upstream authentication, explicitly log in providers, and revoke clients.
- `alloy/node`: validate node configuration, optionally maintain a handshake-only session, and obtain authorized provider/MCP connection settings.
- `alloy/mcp`: typed Streamable HTTP configuration and native endpoint/client settings, not an MCP tool API. See [native usage](../mcp/README.md).
- `alloy/mcp/notion`: Notion-hosted MCP configuration with explicit browser OAuth, namespaced credential persistence, refresh, and an optional dedicated MCP-token environment override.
- `alloy/provider`: `Config`, authentication callbacks/helpers, and `Connection` settings; no universal inference API or model catalog.
- `alloy/provider/openai`, `alloy/provider/google`, `alloy/provider/anthropic`: server-side authentication integrations and native Go SDK configuration helpers.
- `alloy/credentials`: opaque, locked credential records and a namespaced encrypted local store. Integration-specific login, refresh, identity, and entitlement rules are not part of this storage contract. See [credential storage](../credentials/README.md).
- `internal/` packages implement protocols, gateway enforcement, and storage internals; they are not public extension APIs.

Only the Go node/server SDK is implemented. The separate [prototype guides](README.md#prototypes) do not establish support in this SDK.

## Server construction and lifetime

1. `server.New()` constructs an instance without sockets, goroutines, credential reads, or file writes.
2. `AddProvider`, `AddMCP`, and `AddClient` configure it before `Run`; configuration is rejected during login or after startup begins. Registering a connection grants no client access.
3. `Login(ctx, server.LoginOptions{Method: ...})` explicitly runs registered provider and MCP login callbacks sequentially before startup. `server.LoginOptions` aliases the existing `provider.LoginOptions`, preserving callers; MCP integrations receive their typed options with the selected method. Connections with no login callback use their credential check instead, surfacing any key/setup guidance it returns. Named failures are collected so later setup is attempted; cancellation stops the sequence. `CheckAuth(ctx)` runs available credential checks without opening a listener and reports all returned failures. Normal startup never launches browser login. Whether a valid login is reused or explicitly renewed belongs to the integration.
4. `Run(ctx)` checks configured provider/MCP authentication, binds `127.0.0.1` on an available port, and blocks until cancellation or serving failure. It closes sessions/listener and releases gateway idle connections during shutdown. Startup, serving, and shutdown failures are returned; ordinary cancellation returns nil when cleanup succeeds.
5. A server instance runs once, including failed or canceled startup. A subsequent `Run` returns `server.ErrAlreadyRun`.

`Ready()` closes once the listener is bound and serving is starting. It never closes on startup failure and stays closed after shutdown; observe the run result or context as well. `Addr()` is empty before binding and retains the last bound address afterward, so neither accessor is a continuing health check.

The listener exposes a health check, node sessions, and registered provider/MCP routes. There are no administrative HTTP endpoints, durable client registry, event transport, workload runner, or configurable remote listener in this slice. Internal route paths are not public authoring APIs; distribute the URL returned by connection settings to native tools.

## Node configuration and optional session

`node.New(node.Config{Name, ServerURL, ClientToken})` validates configuration without connecting or starting processes:

- `ServerURL` must be HTTP with a literal loopback IP and explicit valid port, without user credentials, non-root path, query, or fragment. Remote URLs and hostnames are rejected.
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

- `server.Client` binds a unique name and token to explicitly registered `Providers` and `MCP` names, with optional `ExpiresAt`. Tokens must contain 32–4096 printable non-whitespace ASCII characters; operators must generate them randomly and provision them securely. The two grant namespaces are independent.
- The registry stores SHA-256 token hashes in memory. Grants are provider-wide: all supported HTTP operations beneath that connection's fixed upstream base URL, not only inference.
- Zero expiry lasts until revocation or process exit. `RevokeClient(name)` prevents subsequent authenticated session admissions and provider/MCP HTTP requests, but does not cancel already admitted work, end an already admitted SSE stream, or disconnect an existing handshake-only session.
- A connection's token retains all the client's grants. Selecting one connection does not narrow the token. Treat `Token()` as usable authority, avoid logs/arguments/source files, and do not reuse tokens across servers.
- No model/operation allowlists, spending/concurrency quotas, automatic token issuance/renewal, or delegation authority are implemented.
- Browser-origin node/provider requests are rejected. Loopback is not authentication or hostile-code isolation; same-user processes may steal credentials. Verified remote server identity and TLS are not implemented by this transport.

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

`srv.AddMCP(name, mcp.Config{URL, Auth, ...})` registers one fixed upstream **Streamable HTTP endpoint**, whether already hosted remotely (including Vercel) or running on a local loopback HTTP service. Alloy forwards to it; it does not deploy or own that upstream process. `server.Client.MCP` explicitly grants connection-wide access. Distinct account connections use distinct registration names; registrations do not merge catalogs, rename tools, or imply client access. HTTPS is required except for literal-loopback HTTP. An explicit concurrency-safe `Auth` callback owns upstream authentication, including supported refresh; use a no-op callback only for an intentionally unauthenticated upstream. Optional `CheckAuth` participates in startup preflight, and optional typed `Login` participates in explicit server setup. The gateway itself does not synthesize OAuth flows; the Notion integration below implements one specific upstream flow. There is no downstream OAuth authorization server.

`n.MCP(ctx, name)` checks authorization independently of `n.Run`, using a five-second access-check timeout, and returns `mcp.Connection`:

- `URL()` is the Alloy Streamable HTTP endpoint, not the upstream URL.
- `Token()` is the existing Alloy client credential, retaining all its grants, not a newly narrowed token or upstream credential.
- `HTTPClient()` adds that credential only to the exact configured endpoint, rejects redirects and environment proxies, and has no total timeout truncating SSE. Native clients and callers own cancellation, reconnection, and stream cleanup.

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

### Notion upstream authentication

`notion.MCP(store)` configures Notion's hosted endpoint; callers supply a `credentials.Store` with an explicit server/integration/account namespace. Construction performs no credential reads or network requests. `NOTION_MCP_TOKEN`, when supplied, takes precedence over managed OAuth, requires printable bearer-token syntax, and is neither persisted nor remotely validated at setup. It must be a dedicated Notion MCP token, not an ordinary integration key; eligibility is determined by Notion.

Without an environment token, explicit `srv.Login` refreshes if needed and verifies a saved token with Notion's introspection endpoint before reusing it. An inactive token is cleared and browser authorization is offered, even if local expiry has not elapsed; transient status-check failures retain credentials and report an error. Normal startup checks local token validity/refresh, not remote introspection. Metadata/resource discovery and dynamic client registration use the official MCP SDK's OAuth helpers. Discovery, registration, exchange, introspection, and refresh HTTP are restricted to the configured Notion HTTPS origin, with redirects and environment proxies disabled. Only the `default` scope is requested, not enterprise authorization-management scopes. Public-client registration and advertised S256 PKCE are required; authorization uses random state, a one-use host-checked local callback, issuer validation, a five-minute deadline, and OAuth2 code exchange with resource binding. The browser link is printed and automatic opening is attempted; this is not remote-browser callback mediation.

Client registration is saved **before browser consent**, encrypted by the supplied store, so cancellation does not force re-registration. Its exact loopback callback URL/port is retained and reused for reauthorization; an occupied port produces an explicit error rather than silently replacing the client registration. Unknown or unreadable credential records are not overwritten. Where Notion supplies user/workspace IDs, they are retained across refresh and reauthorization must match them; this is not OIDC identity verification or a guarantee of identity fields for every account.

Startup and request authentication load/refresh/save under one store lock, supporting the default store's cross-process serialization. Rotated refresh tokens are saved with the access token before use. Refresh includes the MCP resource parameter, observes request cancellation, and never opens a browser. `invalid_grant` clears the saved tokens while retaining registration/identity and reports explicit setup requirements rather than retrying the same dead grant. Transient refresh or persistence errors fail the request; native calls are not replayed automatically. Missing credentials include browser/MCP-token setup guidance. Login and preflight errors are intended for the server operator; ordinary gateway failures remain sanitized.

The alpha node only lists Notion tools; it does not invoke tools, supply them to the model, or send workspace content to OpenAI. Mock tests cover PKCE/code exchange, state/replay/issuer rejection, credential reuse, registration retention, identity mismatch, serialized refresh/rotation, terminal invalid grants, and storage failures. Official Notion documentation/metadata checked 2026-11-29: [setup and plan requirements](https://developers.notion.com/guides/mcp/get-started-with-mcp), [client authentication requirements](https://developers.notion.com/guides/mcp/build-mcp-client), and [authorization-server metadata](https://mcp.notion.com/.well-known/oauth-authorization-server).

A [manual alpha run on 2026-11-29](../examples/alpha/README.md#live-validation-2026-11-29) completed Notion and ChatGPT browser authorization and credential persistence, started the Alloy server, listed the live Notion tool catalog through the gateway, and completed native OpenAI streaming inference. This validates the local read/discovery path for the tested account/workspace, not every Notion plan, Notion tool invocation/write access, live refresh/reauthorization edge cases, or universal harness compatibility. A reported browser “Invalid MCP state” page did not prevent this successful run; its cause was not established. General multi-service OAuth discovery/onboarding, logout UI, and downstream OAuth remain outside this integration.

## Harness configuration and support proposal

**Status: proposed architecture, not implemented harness integrations.** Alloy's provider and MCP gateways are intended to let users keep using their preferred harnesses while Alloy supplies configured resources. A harness runs on its chosen machine and uses resources configured or authorized by Alloy; Alloy does not thereby take over that harness's agent loop, workspace, tools, approvals, or sandbox. The current SDK has no common harness configuration/deployment API, remote node enrollment, TypeScript connection API, or harness lifecycle manager.

The initial harnesses to assess are **OpenCode, Pi, Codex, and Claude Code**. The proposal is to provide the provider/MCP connection settings and other required configuration upstream from the Alloy server, then let users use each harness normally on its node. The exact configuration format and any additional settings needed by each harness remain to be researched and validated. Upstreamed configuration must contain Alloy endpoints and node-authorized Alloy credentials—not upstream provider secrets. Existing provider grants are connection-wide, so resource exposure must remain explicit.

### OpenCode remote pairing proposal

OpenCode's server/client architecture is a candidate for a centrally configured harness instance: Alloy could supply configuration and launch instructions for an OpenCode server on the Alloy machine or another selected machine, and local OpenCode terminal/GUI clients could pair with that server remotely. The server-side OpenCode instance would use Alloy-registered resources, including an Alloy provider connection for inference and configured MCP connections/tools. The OpenCode server would retain the provider's Alloy connection/token; paired local clients would not receive the upstream OpenAI credential.

This is a configuration-and-launch direction, not a commitment for Alloy to supervise the OpenCode process. Alloy is expected primarily to provide configuration and launch details. Remote pairing, required OpenCode authentication/configuration, resource setup, and compatibility with Alloy's gateway must be validated. In particular, a shared harness credential means Alloy sees the OpenCode server as the provider client; Alloy must determine how to restrict resource use for individual paired clients at the OpenCode access boundary or through verified identity propagation. Provider grants alone do not provide per-client restrictions inside a shared harness session.

### Other harnesses

For Pi, Codex, and Claude Code, the current direction is to configure the harness on the node with Alloy-provided provider, MCP, and other applicable resource settings, so users can operate the harness in its normal environment. This is not yet a claim that each supports remote pairing or that every resource/configuration option is compatible. Assess each harness's supported configuration, authentication, remote/session model, and ability to restrict resource access before defining an adapter or promising support. Local harness tools and workspace access remain local to the machine running the harness unless an explicit, separately authorized mechanism is designed.

| Harness | Proposal to assess | Current status |
| --- | --- | --- |
| OpenCode | Alloy-provisioned configuration and launch details for a server instance; remote local terminal/GUI clients pair with it. | Not implemented or validated; per-paired-client resource restrictions are open. |
| Pi | Configure its provider/MCP and other resource settings on the node; user operates Pi normally there. | Not implemented or validated; remote sharing model is open. |
| Codex | Configure Alloy resources for the node-side harness where its supported interfaces permit. | Not implemented or validated; SDK/CLI/app modes and compatibility need separate investigation. |
| Claude Code | Configure Alloy resources for the node-side harness where its supported interfaces permit. | Not implemented or validated; supported configuration and remote access need separate investigation. |

OpenAI's `@openai/codex-sdk` is a harness SDK, distinct from the native OpenAI inference SDK supported above. Its endpoint/key configuration knobs make Alloy gateway wiring a candidate, not a validated Alloy integration. The experimental Codex prototype is not evidence of current public SDK compatibility. Before claiming Codex support, verify selected endpoint/authentication instead of ambient login, HTTP Responses transport instead of unsupported upgrades, model/account entitlement, request size, and stream deadlines.

### Future helper capability delivery

A future helper server may help make Alloy-configured capabilities available on another machine for these harnesses. That work is explicitly deferred: helper placement, enrollment, identity, transport, credential delivery, and per-resource authorization are not designed or implemented by this proposal. A helper must not copy an upstream provider secret or silently turn resource access into host-execution authority. See [proposed SSH-assisted enrollment](runtime.md#proposed-ssh-assisted-helper-enrollment) for the earlier enrollment direction; it does not yet define harness capability delivery.

Generic harness composition remains [proposed design](server.md#harness-options-compose-approved-capabilities). A provider grant does not authorize host execution or relocate files/tools to the server.

## Explicitly outside the current product slice

Interactive `alloy key-gen`, server-issued workload credentials, delegation policies, persistent machine identities, SSH provisioning, helpers, remote enrollment/TLS, OIDC workload exchange, general capability registries/resource APIs, event delivery, managed execution, and other-language SDKs are not implemented here. Existing credential storage is a local building block, not an administrative vault service or client-token issuance system.

See [proposed key issuance](security.md#proposed-interactive-key-issuance-and-delegation) and [proposed SSH-assisted enrollment](runtime.md#proposed-ssh-assisted-helper-enrollment) for the selected direction and remaining open details.
