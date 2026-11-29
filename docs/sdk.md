# SDK: current Go contracts

**Status: implemented local SDK slice, reviewed 2026-11-28.** This document describes the current public contracts and limitations, not a production-readiness claim. Proposed CLI issuance, delegated enrollment, remote helpers, and harness composition are not implemented here. See [server design](server.md), [security proposals](security.md), and [runtime proposals](runtime.md).

## Scope and package ownership

- `alloy/server`: construct/run a local server, register providers and clients, check/login provider authentication, and revoke clients.
- `alloy/node`: validate node configuration, optionally maintain a handshake-only session, and obtain authorized provider connection settings.
- `alloy/provider`: `Config`, authentication callbacks/helpers, and `Connection` settings; no universal inference API or model catalog.
- `alloy/provider/openai`, `alloy/provider/google`, `alloy/provider/anthropic`: server-side authentication integrations and native Go SDK configuration helpers.
- `alloy/credentials`: opaque, locked credential records and a namespaced encrypted local store. Integration-specific login, refresh, identity, and entitlement rules are not part of this storage contract. See [credential storage](../credentials/README.md).
- `internal/` packages implement protocols, gateway enforcement, and storage internals; they are not public extension APIs.

Only the Go node/server SDK is implemented. The separate [prototype guides](README.md#prototypes) do not establish support in this SDK.

## Server construction and lifetime

1. `server.New()` constructs an instance without sockets, goroutines, credential reads, or file writes.
2. `AddProvider` and `AddClient` configure it before `Run`; configuration is rejected during login or after startup begins. Registering a provider grants no client access.
3. `Login(ctx, options)` explicitly runs registered login callbacks before startup. `CheckAuth(ctx)` runs available credential checks without opening a listener. Normal startup never launches browser login.
4. `Run(ctx)` checks managed authentication, binds `127.0.0.1` on an available port, and blocks until cancellation or serving failure. It closes sessions/listener and releases gateway idle connections during shutdown. Startup, serving, and shutdown failures are returned; ordinary cancellation returns nil when cleanup succeeds.
5. A server instance runs once, including failed or canceled startup. A subsequent `Run` returns `server.ErrAlreadyRun`.

`Ready()` closes once the listener is bound and serving is starting. It never closes on startup failure and stays closed after shutdown; observe the run result or context as well. `Addr()` is empty before binding and retains the last bound address afterward, so neither accessor is a continuing health check.

The listener exposes a health check, node sessions, and registered provider routes. There are no administrative HTTP endpoints, durable client registry, event transport, workload runner, or configurable remote listener in this slice. Internal route paths are not public authoring APIs.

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

- `server.Client` binds a unique name and token to explicitly registered provider names, with optional `ExpiresAt`. Tokens must contain 32–4096 printable non-whitespace ASCII characters; operators must generate them randomly and provision them securely.
- The registry stores SHA-256 token hashes in memory. Grants are provider-wide: all supported HTTP operations beneath that connection's fixed upstream base URL, not only inference.
- Zero expiry lasts until revocation or process exit. `RevokeClient(name)` prevents subsequent authenticated session admissions and provider requests, but does not cancel already admitted requests or disconnect an existing handshake-only session.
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

## Harnesses: not yet supported integrations

OpenAI's `@openai/codex-sdk` is a harness SDK, distinct from the native OpenAI inference SDK supported above. Its endpoint/key configuration knobs make Alloy gateway wiring a candidate, not a validated Alloy integration. The experimental Codex prototype is not evidence of current public SDK compatibility.

Before claiming support, verify Codex's selected endpoint/authentication instead of ambient login, HTTP Responses transport instead of unsupported upgrades, model/account entitlement, request size, and stream deadlines. There is no current Alloy TypeScript connection API or Codex setup helper.

When Codex runs on a node, its agent process, tools, workspace, approvals, and sandbox remain that node's responsibility. A provider grant does not authorize host execution or relocate files/tools to the server. Generic harness composition remains [proposed design](server.md#harness-options-compose-approved-capabilities).

## Explicitly outside the current product slice

Interactive `alloy key-gen`, server-issued workload credentials, delegation policies, persistent machine identities, SSH provisioning, helpers, remote enrollment/TLS, OIDC workload exchange, MCP/resource gateways, event delivery, managed execution, and other-language SDKs are not implemented here. Existing credential storage is a local building block, not an administrative vault service or client-token issuance system.

See [proposed key issuance](security.md#proposed-interactive-key-issuance-and-delegation) and [proposed SSH-assisted enrollment](runtime.md#proposed-ssh-assisted-helper-enrollment) for the selected direction and remaining open details.
