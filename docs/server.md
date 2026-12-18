# Servers

The server is Alloy's shared foundation for **capabilities, authentication, access policy, and event coordination**. The personal intelligent system grows through communicating nodes—ordinary code, programs using intelligence, and future YAML agent calls—not by putting every program's behavior inside the server.

This document describes how to define and compose that foundation. [Architecture](architecture.md) explains system relationships, [Nodes](node.md) covers participating programs, [CLI](cli.md) owns terminal workflows, and the [SDK reference](sdk-reference/README.md) covers exact public API contracts. Start with the [SDK guide](sdk.md) for programming concepts and small examples.

## Authoring model and current status

- **Available today:** the CLI adds, updates, removes, and inspects resources, authentication profiles, and native harness profiles incrementally. One versioned `server.json` backs each CLI-managed server with explicit same-user access; users need not author it. CLI edits validate before saving, restart running servers to apply, and leave stopped servers stopped. Credential setup and logout do not restart the daemon.
- **Go embedding:** applications can register HTTP/provider/MCP connections, inline auth or optional named profiles, client grants, harness profiles, and durable events. An experimental TypeScript SDK consumes provider/MCP connections and events; it does not declare servers or resolve general HTTP connections.
- **Separate execution modes:** a CLI-managed server owns its configuration/lifecycle; a Go-embedded server belongs to its application. Do not silently merge JSON with Go/TypeScript definitions or require language-specific declaration SDKs.

New CLI servers start with explicit unauthenticated provider and harness declarations; `create --clean` opts out. See the [CLI onboarding defaults](cli.md#creation-names-and-locations) for aliases, methods, and profile defaults. These are creation-time conveniences, not hidden runtime registrations, automatic login, or upstream readiness. Existing/edited definitions are not reseeded on restart.

Nodes may live in separate projects and own their lifecycle. Registering a node project does not install it, execute it, or grant access. See [local project behavior](node.md#cli-managed-local-projects).

## JSON-first server definition

JSON is the canonical backing format and an advanced/agent-editable escape hatch; [CLI authoring](cli.md#capability-authoring) is the normal interface. `alloy definition validate <file>` checks a version 1 definition without applying it; `alloy definition schema` prints its editor JSON Schema. The CLI compiles this definition into the existing Go server registrations, not a parallel runtime. Pre-release private catalog configurations are rejected with recreate guidance, not migrated or reinterpreted. Go embedding remains independent.

```json
{
  "schema_version": 1,
  "name": "teralith",
  "access": { "mode": "same_user" },
  "auth": {
    "deployment-service-account": {
      "driver": "api_key",
      "source": { "type": "managed" },
      "setup": {
        "url": "https://deployments.example.com/settings/service-accounts"
      }
    },
    "notion-work": {
      "driver": "mcp_oauth",
      "source": { "type": "managed" }
    }
  },
  "resources": {
    "openai": {
      "use": "alloy.openai"
    },
    "deployment-control": {
      "kind": "http",
      "endpoint": "https://deployments.example.com/v1",
      "auth": {
        "profile": "deployment-service-account",
        "apply": { "type": "header", "name": "X-API-Key" }
      },
      "limits": { "timeout_seconds": 30, "max_request_bytes": 1048576 }
    },
    "notion": {
      "kind": "mcp",
      "endpoint": "https://mcp.notion.com/mcp",
      "auth": { "profile": "notion-work" }
    }
  },
  "harness_profiles": {
    "research": {
      "provider": "openai",
      "mcp": ["notion"],
      "opencode": { "model": "selected-model", "api": "openai-responses" }
    }
  }
}
```

Here, `deployment-control` represents an organization's deployment API: nodes could inspect rollout health, correlate failures with code changes, or request a rollback using its native API and approved access. It is an illustrative HTTP service, not a built-in Alloy deployment adapter.

`alloy.openai` expands to the fixed OpenAI API endpoint with a managed API key. Separate resource aliases have independent credential bindings unless they explicitly share an auth profile. See [provider declarations](sdk-reference/providers.md#custom-upstreams-and-gateway-presets) for other gateway presets and custom providers.

### Definition ownership

- **Authentication** describes credential acquisition/renewal, method, source, and setup requirements. Inline declarations are the default, especially in Go embedding; optional named profiles enable explicit sharing. The draft JSON above illustrates the shared form, not a requirement to name every credential. Compatibility depends on account, audience, scopes, and accepted credential type.
- **Resources** name typed connections, endpoints, auth references, and limits. Known adapters provide defaults and protocol policy; generic supported connections do not require a vendor-specific package.
- **Harness profiles** compose connections and native options. A recipe does not run a harness or create invocation authority.
- **Access policy** determines Alloy-side permissions, separately from upstream authentication. `same_user` illustrates the existing broad local trust model, not authority to export it remotely. Scoped bindings must not contain inline tokens.
- **Private state** holds a stable random credential namespace and node registrations in `state.json`; runtime bindings, snapshots, logs, locks, and the event database remain private beside the definition. The generated `.gitignore` permits only `server.json` and `.gitignore`. Encrypted credentials live in the OS-user credential store, never in the definition. Copying only the definition does not copy identity or authority. Renaming a resource creates a different binding; changing its endpoint/method cannot silently reuse incompatible credentials.

### Validation and application

CLI edits and manual edits must use the same strict validation/composition path. Offline validation now rejects unknown or duplicate fields, unsupported versions/kinds, unresolved references, unsafe endpoints, incompatible driver/method/source/application choices, null fields, input over 1 MiB, and excessive nesting. An unknown kind is not implicitly HTTP, and an older CLI must not rewrite a newer definition. The editor schema describes structure; Go validation additionally checks references, origins, and adapter compatibility.

Loading, inspecting, or validating a definition never logs in, refreshes credentials, executes extensions, or installs dependencies. `configure` validates a complete candidate before an atomic write; CLI writers serialize with the server operation lock and reject detected concurrent edits. `apply` validates/composes before stopping the existing daemon and pins the candidate in private `launch.json` so a racing manual edit cannot change the child startup revision. Invalid candidates leave the daemon running. `status` reports pending/invalid definitions separately from liveness, and `stop` still works with an invalid authored file.

CLI authoring applies changes by restarting a running daemon, invalidating old local SDK bindings; explicitly stopped servers stay stopped. Whole-file `configure` and direct edits still require explicit `apply`. There is no hot reload. `last-applied.json` and `previous-applied.json` retain accepted definitions for recovery. The [installed default's supervisor](cli.md#installation-and-startup) restarts from the last accepted snapshot after a crash/sign-in, never from pending manual edits; explicit stops are durable. Other servers remain detached unless selected for installation. Activation failures retain the candidate and report the failure; automatic recovery may resume the accepted revision but is not a transactional rollback of SQLite or upstream effects. To restore the authored definition itself, copy a valid accepted snapshot into `server.json` and apply it. Failed candidate validation does not replace these snapshots.

### Source and deployment state

Server definitions, node code, and optional artifacts can live in user-owned Git repositories, together or separately. Embedded applications retain their normal deployment process. Publishing a revision does not deploy it, and observing a node does not grant source-editing or deployment authority.

Source/artifact revisions, configuration, credentials, and runtime database state have different lifecycles. A source rollback does not undo delivered events, migrations, or external side effects. Keep secrets, event databases, and logs outside Git. Hosting, build/deployment automation, backup/restore, and compatibility/rollback mechanisms remain future work rather than a selected deployment framework.

## Service connections and access

Providers, general HTTP services, and HTTP MCP share connection/auth foundations but retain their own adapters and access permissions:

- **Provider:** native inference/service access with known-provider defaults and compatibility rules, not a universal model router.
- **HTTP service:** an approved API connection usable through compatible HTTP/native SDK clients. Go `AddHTTP`, `node.HTTP`, independent HTTP grants, and JSON authoring are implemented.
- **MCP:** a native MCP connection with its discovery, resource-bound authorization, sessions, and protocol behavior intact.

Keep protocol adaptation, named account/auth selection, and client access grants distinct. Sharing an auth profile does not grant access to every resource that uses it. A vendor's REST, MCP, and harness credentials are not automatically interchangeable.

### Explicit no-auth upstreams

An intentionally unauthenticated upstream uses `service.NoAuth{}` in Go, or JSON `"auth": { "mode": "none" }`. It is mutually exclusive with profile/source/application settings and must be supported by the adapter. Missing configured credentials never mean anonymous fallback.

MCP is the JSON-specific exception to requiring an explicit auth declaration: omitted `auth` resolves to `mcp_native`, a distinct protocol-negotiation mode, not `none`. Local status starts as `unknown`. Only a single unambiguous MCP initialize request may run without credentials; a successful native JSON/SSE initialize result records public access, while an upstream 401 records an OAuth setup requirement. Subsequent application operations are blocked until the resource is known public or has usable OAuth credentials. A formerly public endpoint returning 401 becomes setup-required; it is not automatically retried. Backend/corrupt-record failures never permit anonymous fallback.

Explicit setup owns discovery/consent and retains MCP issuer/resource/client approval rules. Inspection remains offline, and ordinary calls never open a browser, follow challenge URLs to arbitrary origins, or replay operations after login. An absent record is not authenticated readiness. Explicit `none` disables negotiation for an intentionally public endpoint. Go callers can opt into the same behavior with `mcp.NativeAuthorization{}`; existing zero-value `mcp.Config` semantics are unchanged.

Go and CLI inspection report `not_required` for explicit no-auth, and setup is a no-op. Alloy-side grants, endpoint/transport limits, and caller-credential stripping still apply. No upstream login does not mean public node access or public network exposure.

### Share access, not upstream secrets

Prefer native-compatible Alloy endpoint settings and the client's Alloy credential over exporting upstream credentials. Requests follow **node native client → Alloy gateway → upstream service**; application code stays on the node, and the server handles upstream authentication. The gateway sees request/response content and is an availability/bandwidth dependency.

Current resolved credentials retain the client's existing Alloy grants; they are not newly narrowed per-resource tokens. A native connection also does not imply operation/model/tool restrictions Alloy cannot enforce. An integration that genuinely requires local credential delivery needs an explicit design, never a silent fallback. See [native connection boundaries](security.md#native-connection-boundaries).

## Common service and setup lifecycle

`alloy/service` supplies inline authentication, optional named sharing, and lifecycle-aware Go driver dependencies; the JSON compiler maps built-in declarations into those APIs. JSON may select built-in policies such as the [OpenAI SIWC policy](sdk-reference/providers.md#openai); executable or operator-supplied Go bindings are not accepted from JSON. See the [HTTP/auth usage guide](../service/README.md) and [service API reference](sdk-reference/service.md). Keep these responsibilities distinct:

1. **Acquisition:** API-key entry, supported browser/OAuth flows, or another supported way to obtain authority.
2. **Source:** managed storage, an explicit environment reference, or a future external source/backend.
3. **Application:** bearer/header auth, signing, or transport credentials supported by the adapter.
4. **Setup metadata:** URLs and instructions that help users provision the required account/client/key.

Known-service adapters supply presets and policy over this foundation. They must reject unsupported combinations rather than imply that selecting a method makes an upstream support it.

### Unknown services and generic OAuth

A custom HTTP or provider endpoint can use `service.OAuth` in Go or the JSON `oauth` driver **without custom auth callbacks**, with an approved issuer for discovery or explicit authorization/token endpoints, a registered public client, fixed loopback redirect, scopes, and optional resource. Built-in provider adapters accept only their supported methods.

Generic OAuth supports authorization code with S256 PKCE and public-client token requests. Go declarations may attach an `OAuthPolicy` for server-issued dynamic public-client registration over an ephemeral loopback callback, host-bound OIDC identity verification via issuer JWKS, required granted scopes, bounded/rotating token policies, exact method/path request restrictions, and logout that retains registration metadata. These are shared engine capabilities configured by policy; vendor-specific policy values live with provider presets rather than the HTTP engine or MCP. The [OpenAI SIWC option](sdk-reference/providers.md#openai) is one such declarative policy. The JSON `oauth` driver remains a static registered client; built-in `openai_siwc` maps to its preset policy.

Confidential clients, device/client-credentials flows, discovery fallback for OIDC, and arbitrary dynamic registration endpoints are not implemented. Discovered endpoints stay on the approved issuer origin. Discovery does not approve arbitrary destinations or automatically register an OAuth client; policy-driven dynamic clients still use the configured issuer origin and exact callback path. Proprietary exchanges or signing outside supported configuration may use a trusted Go driver.

MCP retains its own authorization policy: discover/approve the protecting authorization server and obtain authority bound to that MCP resource. A REST token or another MCP audience is not a substitute. Client registration, account continuity, and entitlements remain integration-specific.

### CLI-owned setup

For a running daemon, explicit setup uses separately authorized, five-minute local management sessions. The daemon owns credential changes and coordinated renewal; the CLI handles browser interaction and protected input. The management session keeps consent URLs and secrets out of daemon logs and ordinary inspection. Ordinary requests never open browsers or prompt. See the [CLI login, status, and logout workflow](cli.md#resource-login-status-and-logout).

### Alloy-owned renewal and availability

Managed OAuth declarations renew supported credentials under the store's coordinated load/refresh/save lock, validate replacements, and persist rotations before use. During browser login, the shared HTTP/provider OAuth engine (including Sign in with ChatGPT) releases the credential-record lock before consent and reacquires it before saving. If the record changed during consent, login refuses to overwrite it. MCP OAuth holds the credential-record lock through browser consent. External sources/backends must make renewal ownership explicit.

Transient network/upstream failures preserve saved authority and remain distinguishable from a real re-login requirement. Revoked consent, expired/revoked refresh authority, changed required permissions, or an upstream with no renewal mechanism can still require explicit setup. Background renewal policy remains to be designed; inspection stays side-effect-free.

Go declarations and CLI JSON servers start even when some services lack credentials, reporting setup warnings and leaving affected capabilities unavailable while others remain usable. Calls with configured authentication fail before unauthenticated forwarding; native MCP's initial negotiation is the explicit exception described above. Invalid configuration and essential daemon failures still fail startup. Credentials being present do not prove upstream connectivity or entitlement.

## Harness options compose approved capabilities

Harness profiles are lightweight composition today: registered provider/MCP dependencies plus Codex or OpenCode options. Nodes resolve them and use native clients/launchers; resolution does not execute a harness. See [implemented profiles](sdk.md#harness-profiles).

Detailed per-harness optimization is deferred. Preserve useful native controls—OpenCode configuration versus Codex SDK options—rather than flatten them into a universal configuration object. Apply progressive disclosure to CLI/options/YAML composition: defaults and references first, advanced native settings when needed.

Future native-format import/export belongs to the [CLI authoring direction](cli.md#future-composition-and-import), not a second server configuration model. Remote settings need host-reachable endpoints and explicit credential provisioning; generating configuration alone grants no authority or execution. These adapters are not implemented.

Future YAML agent-call nodes can reference a profile; an omitted model uses the profile's model default. See [agent-call declarations](node.md#proposed-yaml-agent-call-nodes).

### Callable agent execution

**Future direction, not implemented by profile resolution.** A callable agent is an execution capability with a selected host, runtime identity, dependency/workspace access, and a run/session lifecycle. It should expose progress/streaming, results, cancellation, and coherent disconnection/recovery to both connected local interfaces and headless nodes. The UX goal is remote execution that feels local, not just generated launch configuration.

Adapt a harness's native server/client boundary where available, including OpenCode's. For harnesses without one, use a supported SDK/process interface behind a suitable runtime/session adapter. Test native-client compatibility per adapter/version rather than promise that arbitrary clients attach unchanged. The existing local relay examples are not a general remote-agent service.

Run/session identity and ownership, persistence, idempotency, time/resource limits, cancellation, reconnection, and result retention remain to be designed; no transparent migration or exactly-once execution is implied. Host-local endpoints and workspace paths refer to the execution host, not the caller's machine. A disconnected host is unavailable, not permission to silently relocate or replay work. Credentials stay where consumed unless explicitly delivered. Pairing/placement remain [architectural questions](architecture.md#pairing-direction), and invocation/dependency permissions remain [separate boundaries](security.md#proposed-service-authentication-and-remote-provisioning).

### Skills and existing configuration

Skills remain proposed named, versioned instruction/artifact resources that profiles can reference. Support both Alloy-managed copies and explicit local file/directory references. Local references remain host-local, not automatically available to a remote harness; storage layout, update/version semantics, and delivery remain open.

During install/setup, offer discovery and user-approved import of skills and relevant nonsecret configuration from installed agents. Preview selections and conflicts; do not silently copy credentials or overwrite setup. Loading a skill does not execute its scripts or grant access. Further skill design is deferred.

## Executable extensions and later resource kinds

**Optional escape hatch, not implemented infrastructure.** Built-in declarations should cover ordinary headers, sources, setup URLs, and supported OAuth. Custom code is for genuinely unsupported behavior such as a company's token exchange or an organization's secret service. Prefer native MCP for custom tools rather than invent a general plugin framework.

An integration may live beside `server.json`, for example under `extensions/company-auth/`, or be an installed artifact referenced explicitly. This is not an auto-loaded directory convention. Package related behavior together instead of requiring one executable per callback. A future scaffold/small SDK should hide protocol, cancellation, and error plumbing so authors implement integration behavior.

The versioned invocation protocol, supported languages/packaging, process ownership, and scoped secret handoff need concrete integration tests before design is settled. Inspection must not execute code; a reference must not install dependencies or let an extension grant itself access. In Go embedding, the same custom behavior can use ordinary in-process callbacks or an injected credential `Store`, without a subprocess. See [credential backends](../credentials/README.md#proposed-sources-and-backend-extensions).

Later resource kinds such as callable agents, skills, and gRPC services need their own adapters and lifecycle design, not speculative registration APIs here. Connecting an existing local model endpoint is distinct from managing the model process. Placement and provisioning remain [architectural questions](architecture.md#distribution-and-open-decisions).

### Future host capabilities

Nodes should eventually be able to request explicitly approved shell access on a selected server or node machine. That is separate from an ordinary program's direct OS access and is not granted by pairing or an agent profile. The execution/approval/isolation mechanism remains open.

Service-specific CLI operations are also deferred. Shared account setup does not make HTTP, MCP, and CLI tokens interchangeable. Any implementation must identify the execution host and credential ownership, preserve the user's existing configuration, and distinguish narrow supported operations from general shell authority. No CLI adapter catalog or execution protocol is selected.

## Current server request processing

These sections explain the implemented local gateways and event broker, not the proposed JSON loader or remote runtime. Exact exported settings/defaults are in the [API reference](sdk-reference/README.md); the security interpretation is in [Security](security.md).

### Provider access and request path

Resolving a provider makes an independent Alloy access check. The node then constructs native client settings; it does not receive an upstream key. Every later gateway request is authorized again, so previously resolved settings do not bypass revocation.

```mermaid
sequenceDiagram
    participant N as Node / native SDK
    participant S as Alloy gateway
    participant A as Server auth adapter
    participant C as Credential source / store
    participant U as Fixed upstream provider
    N->>S: Resolve named connection with Alloy token
    S-->>N: Access allowed
    Note over N: Construct native client using Alloy endpoint settings
    N->>S: Native request with Alloy token
    Note over S: Check grants, expiry, revocation, path and body limit
    Note over S: Strip caller authentication and ambient headers
    S->>A: Apply upstream authentication
    A->>C: Load / refresh if required
    C-->>A: Upstream authority
    A-->>S: Authenticate server-owned request
    S->>U: Native request with upstream credential
    U-->>S: Native response / stream
    S-->>N: Native response / stream
```

The auth adapter owns account/issuer/entitlement policy; it may use an explicitly selected environment key, managed record, or trusted custom driver. An auth failure does not trigger browser login or automatically replay the upstream operation. Model execution remains upstream; node application code and tools remain on the node.

### Native HTTP gateway behavior

The provider gateway buffers bounded uploads, targets the fixed registered base URL, removes caller auth, cookies, common key headers, and forwarding identity, then invokes server-owned authentication. The forwarding headers stripped from callers (including `Forwarded`, `X-Forwarded-*`, and alternate client-IP headers such as `X-Real-IP`) are also reserved from static header settings and API-key placement. Service-specific query/header restrictions belong in the adapter. Supported native bodies, queries subject to adapter policy, statuses/errors, and response streams are preserved; stream output is flushed incrementally.

The HTTP and provider gateways reject redirects, CONNECT, upgrades/WebSockets (including upstream 101), and traversal-style paths. They suppress upstream informational responses; Alloy still handles `Expect: 100-continue` for uploads. Cookies, authentication challenges, and hop-by-hop fields are stripped from final headers and from both declared and late trailers. Supported trailers pass through. Gateway/auth transport failures use sanitized errors, while native response bodies are not secret-scrubbed. There is no automatic retry or claim of universal native SDK compatibility.

Each HTTP service, provider and MCP registration has its own pool of exchange slots across all clients, even when registrations share authentication or an endpoint. Set `limits.max_concurrent_requests` to 1–1024. Omission or zero selects 32 for HTTP and providers, 64 for MCP. After authorization, a full pool returns 503 without waiting, buffering or calling upstream. A slot covers upload, authentication and streaming through completion or failure. Size each pool for expected long-lived streams and memory: concurrent uploads can retain the slot count times the upload limit plus allocation and transport overhead. Explicit verification runs separately.

HTTP and provider defaults are 1 MiB buffered requests and one minute for the complete exchange, including streams. Native clients have separate deadlines: increasing the gateway timeout does not increase the Go connection client's one-minute timeout. See [configuration defaults](sdk-reference/providers.md#config).

### Native MCP connection gateway

MCP uses the same distinction between Alloy authority and upstream authority, but a separate protocol adapter. Native POST/GET/DELETE target one exact Streamable HTTP endpoint; Alloy does not catalog tools, merge catalogs, or dispatch tool methods itself. Upstream servers execute tools, and clients retain native MCP behavior within the supported transport.

```mermaid
flowchart LR
    Local[Node / local harness] -->|Alloy URL and bearer credential| Gateway[Alloy MCP gateway]
    Hosted[Hosted consumer] -->|Published HTTPS URL and Alloy credential| Tunnel[Explicit MCP-only tunnel]
    Tunnel --> Gateway
    Gateway --> Access[Check connection grant and client-bound session]
    Access --> Auth[Apply upstream auth; map session ID]
    Auth --> Upstream[Fixed MCP upstream]
    Upstream -->|Native JSON / SSE responses| Gateway
```

Hosted consumers receive a credential that is usable by their process/provider; this is explicit Alloy authority delivery, not upstream-secret delivery. A local node discovers published settings through `PublicMCP`; its ordinary MCP settings remain local.

- **Messages:** preserve JSON-RPC bodies, request IDs, protocol negotiation headers, JSON/SSE, SSE IDs/`Last-Event-ID`, and native `Mcp-Method`, `Mcp-Name`, and `Mcp-Param-*` headers. Arbitrary caller headers, credentials, cookies, forwarding identity, queries, and trailers are not forwarded. After authentication, the gateway checks that the exact destination, HTTP method, and protected headers (including any translated session ID) are unchanged. Adding, deleting, or replacing protected metadata fails with 502 before upstream contact. Native resource/elicitation URLs are not rewritten or automatically brokered.
- **Sessions:** replace upstream IDs with random gateway IDs bound to client and connection. Unknown, foreign, expired, or invalidated sessions return 404. An upstream ID change fails closed; successful DELETE/upstream 404 removes the mapping. Sessionless upstreams remain sessionless. Mappings are in memory and disappear on restart; expiry does not issue upstream DELETE.
- **Streaming/cancellation:** flush incrementally and propagate HTTP cancellation/shutdown. MCP cancellation notifications pass through as native messages; canceling HTTP is not a promise that upstream work stops. Existing admitted calls/streams can finish after revocation or mapping expiry.
- **Response metadata and failures:** suppress upstream informational responses and all response trailers. Allow only supported final transport headers, with session IDs translated as above. Reject redirects/upgrades, queries, and invalid session headers. Upstream 401 becomes sanitized 502; other supported native errors pass through.
- **Admission:** defaults are five-minute exchanges, 1 MiB buffered uploads, 64 concurrent exchanges, 1024 session mappings, and 30-minute mapping lifetime from creation. Sessionless traffic also reserves capacity while admitted. Full capacity returns 503 without retries; expiry requires native reinitialization, not gateway replay.

Per-tool grants, content filtering, output-size caps, fairness/rate/spending quotas, stdio ownership/bridging, legacy HTTP+SSE, browser access, and downstream OAuth are not implemented. Tests cover native Go SDK JSON/SSE, stateful/sessionless exchanges, protocol versions `2025-11-25` and `2026-07-28`, and gateway isolation/cancellation/limits—not every native feature or harness. See [MCP settings](sdk-reference/mcp.md) and [native usage](../mcp/README.md).

### Upstream MCP OAuth

`mcp.Authorization` declares explicit login and request-time authentication under `mcp.Config.Auth`. Construction performs no I/O. Login discovers resource metadata and an approved issuer; a separate-origin issuer must be explicitly selected. Metadata overrides stay on the resource origin, authorization/token/registration endpoints on the issuer origin, and redirects/environment proxies are rejected. Issuer discovery tries path-inserted OAuth metadata, path-inserted OpenID configuration, then issuer-path-appended OpenID configuration when preceding documents are absent.

Explicit login uses a public client, dynamic registration or configured client ID, S256 PKCE, random state, and a one-use host-checked loopback callback with a five-minute login deadline. The setup caller owns browser opening; consent URLs are not daemon log or inspection fields. Registration and its exact callback are persisted before consent for reuse. Upstream identity fields are assertions, not verified OIDC identities.

Records bind the resource/account to issuer/client/scope settings; incompatible settings fail rather than overwrite authority. Startup/requests load or refresh under the store lock and save rotations before use. A terminal invalid grant clears dead token authority while retaining registration for explicit login; transient/malformed upstream failures preserve saved tokens. There is no request-driven browser or automatic operation replay. Optional introspection is an explicit-login check. See [OAuth fields](sdk-reference/mcp.md#upstream-oauth) for supported configuration and lifetime constraints.

Notion is [alpha configuration](../examples/alpha/README.md#notion-hosted-mcp), not a separate public vendor package. Historical live Notion validation exercised the earlier vendor-specific flow; current generic discovery/registration flows are covered by mock OAuth tests. Legacy records are not silently migrated into the resource-bound format.

### Event coordination and storage

The server authenticates exact-subject publication/subscription independently of node sessions. It stores each accepted event and deliveries for subscriptions that exist at acceptance in one SQLite transaction. Event history is separate from delivery state: a publish receipt means accepted, not processed, and new subscriptions do not backfill history.

```mermaid
flowchart TB
    Producer["Producer program"] -->|Publish JSON on a subject| Check["Authenticate and check publish grant"]
    Check --> Commit["Commit event and matching deliveries atomically"]
    Subscriptions["Previously created subscriptions"] -->|Match exact subject at acceptance| Commit

    subgraph Database["Server-owned SQLite state"]
        History["Event history: one accepted event"]
        DeliveryA["Delivery for subscription A"]
        DeliveryB["Delivery for subscription B"]
    end

    Commit --> History
    Commit --> DeliveryA
    Commit --> DeliveryB
    Commit -->|After successful commit| Receipt["Return accepted event ID to producer"]

    WorkerA["Consumer A polls with its Alloy credential"] --> Access["Check subscription ownership and subscribe grant"]
    DeliveryA --> Claim["Claim eligible delivery with a bounded lease"]
    Access --> Claim
    Claim --> Handler["Consumer A runs its application handler"]
    Handler --> Outcome["Report success, failure or cancellation"]
    Outcome --> Update["Update delivery state"]
    Update -->|Acknowledged| Done["Delivery A completed; history retained"]
    Update -->|Retry or release eligible| DeliveryA
    Claim -->|Lease lost or expired| DeliveryA
    DeliveryB --> Offline["Waits while consumer B is offline"]
    Offline -->|B later polls and is authorized| Later["B claims and handles its independent delivery"]
```

Fan-out means separate deliveries for existing subscriptions, not broadcast to every running process. There is at most one active lease per subscription today. A completed delivery does not remove the event's history or complete another subscription's delivery; failures have bounded retries and a retained failed state. This is not an implemented keyed-sharding or managed-worker system.

The default database is `alloy/events/events.sqlite` beneath the OS user config directory; it opens on first event use. An explicit `SetEventStorePath` opens during startup. Use a local filesystem and one server per database. SQLite uses WAL/full synchronous writes with a process lock; this does not imply tested recovery from every filesystem/power-loss failure. There is no automatic pruning or payload encryption. Optional selected-subject logging records IDs/subjects after commit, not a delivery journal.

The server leases deliveries and records acknowledgments/failures; unfinished leases become eligible for redelivery after expiry/restart. The consuming program runs handlers and owns external side effects. See [node-side delivery flow](node.md#event-delivery-flow) and [exact lease/retry contracts](sdk-reference/node.md#durable-events). Retention, replay tooling, keyed sharding, and managed worker activation remain future design.

### Internal implementation boundaries

The [shared HTTP gateway specification and phased plan](http-gateway.md) describes the agreed changes to forwarding and upstream authentication. The boundaries below describe the current implementation.

Public packages expose configuration and native connection values; internal engines receive smaller explicit settings, not SDK facades. Each HTTP service or provider has its own gateway and verification evidence in `server/http_connection.go`. Both use `internal/http/gateway` for forwarding and share request policy, authentication and destination checks with explicit probes in `internal/http`. MCP uses the same forwarding engine in exact-endpoint mode. `internal/mcp/proxy` controls method and header allowlists, client-bound session admission and translation, and MCP response policy. The engine enforces exchange capacity separately from session reservations and checks protected metadata after authentication. `internal/wire` describes private node/server routes. The server checks grants independently for each resource.

`internal/http` shares outbound transports, header/credential helpers, managed-key and OAuth/OIDC mechanics, including optional policy capabilities for dynamic public-client registration, host/identity binding, token/request restrictions, and registration-retaining logout, without owning vendor policy or grants. Shared built-in preset metadata and OpenAI SIWC policy values live in `internal/provider/presets`; provider adapters only declare policy. `internal/provider` retains native OpenAI-compatible SDK setup, and `internal/mcp/auth` owns MCP discovery and OAuth policy. `internal/credentialstore` handles encrypted persistence/locking, `internal/events` handles delivery storage, and `internal/nodesession` handles the optional handshake. The public `credentials` contract remains the injection boundary; no public OAuth framework or dependency on removed prototype packages is introduced. `internal/architecture` tests guard these dependency boundaries.

## Current Go embedding and integrations

Embedding is an existing, application-owned alternative to the CLI-managed definition. Construct and configure the server before `Run`; the application owns startup/shutdown and custom callbacks. Trusted embedded code shares application memory and OS privileges—it is not an isolated extension. Both application code and JSON definitions can be version-controlled; credentials/runtime state stay outside Git.

### Implemented first slice

```go
srv := server.New() // import "alloy/server"
return srv.Run(ctx)
```

`New` has no external side effects. `Run` reports warnings for unavailable auth, opens a local listener, and blocks until cancellation/failure; it never starts browser login implicitly. Capabilities may remain unavailable pending setup without blocking unrelated capabilities. Each instance runs once. `Ready()` and `Addr()` expose startup completion/address. An empty server needs no upstream account. Detailed listener and lifecycle contracts live in the [server reference](sdk-reference/server.md).

### Implemented HTTP and auth declarations

Embedding code registers native APIs with `srv.AddHTTP(name, service.HTTP{...})`, or inference connections with `custom.Provider(service.HTTP{...})` and known-provider `WithAuth` options. Inline auth is the default; `AddAuth`/`service.Use` opt into sharing. `LoginAuth`, `AuthStatus`, `LogoutAuth`, and explicit-network `VerifyAuth` coordinate setup, nonrenewing inspection, local removal, and configured upstream checks. See [HTTP/auth examples](../service/README.md) and the [server API](sdk-reference/server.md#explicit-authentication).

### Implemented provider connections

Configure providers and client grants separately before starting:

```go
if err := srv.AddProvider("openai", openai.Provider()); err != nil {
    return err
}
if err := srv.AddClient("minimal-node", server.Client{
    Token:     os.Getenv("ALLOY_CLIENT_TOKEN"),
    Providers: []string{"openai"},
}); err != nil {
    return err
}
```

Imports are `alloy/provider/openai`, `alloy/server`, and `os`. Use a protected random Alloy token, not a display name or upstream key. Nodes resolve the provider and configure a native client; gateway requests enforce provider-wide grants, expiry, and revocation. See [provider settings](sdk-reference/providers.md), [integration examples](../provider/README.md), and [forwarding behavior](#native-http-gateway-behavior).

### Implemented MCP connections

`srv.AddMCP(name, mcp.Config{...})` registers a fixed Streamable HTTP upstream; `server.Client.MCP` grants connection-wide access. Registration does not launch or host that upstream. `mcp.Authorization` supports explicit browser setup and managed refresh through the common lifecycle; trusted `service.Driver` dependencies handle genuinely custom authentication. See [MCP usage](../mcp/README.md), [API reference](sdk-reference/mcp.md), and [upstream OAuth](#upstream-mcp-oauth).

### OpenAI login and the minimal example

The alpha server configures OpenAI and Notion MCP. Perform its explicit setup, then start the server/node in separate terminals:

```sh
go run ./examples/alpha/server -login
go run ./examples/alpha/server
# Replace PORT with the printed server port; run in another terminal.
go run ./examples/alpha/nodes/minimal-node -server http://127.0.0.1:PORT
```

Use the examples' `.env.example` templates to set the same protected `ALLOY_CLIENT_TOKEN` on both sides. OpenAI uses an API key; setup prompts for it unless the sample is configured with `OPENAI_API_KEY` in the server environment. Notion authorization remains a browser flow. [Managed API keys](../credentials/README.md) are encrypted in the server's credential store. See the [alpha setup](../examples/alpha/README.md) for details.

### Explicit public MCP tunnel

`srv.EnableTunnel(ngrok.Open)` with `alloy/tunnel/ngrok` opts into MCP-only public HTTPS exposure; the alpha server provides `-tunnel`. This does not publish event/provider routes or implement remote node sessions. Grants still apply, and hosted consumers receive Alloy credentials rather than upstream secrets. Configuration, readiness, and failure/shutdown behavior live in [Tunnels](../tunnel/README.md).
