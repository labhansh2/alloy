# Servers

An Alloy server authorizes clients, routes native requests to configured services and coordinates durable events.

## Choose a server model

The server centralizes decisions that would otherwise be repeated in every program: where a service lives, which credential to apply, who can use it, and how to deliver work while consumers are offline. This is how [independently maintained programs](vision.md#what-grows-with-you) can share integrations without sharing deployment schedules.

- **Embedded Go is the primary interface.** The application registers resources and client grants in code, supplies any trusted drivers or stores, and owns startup and shutdown. An embedded server needs neither the CLI nor a definition file. See the [embedding guide](../server/README.md).
- **The CLI and `server.json` are experimental.** A CLI-managed daemon compiles a versioned definition using the same core registration and forwarding logic. It has separate management and supervision and may lag Go features. See the [CLI guide](../cmd/alloy/README.md).

## Same-user discovery and scoped clients

For a personal server, add `server.WithAccess(server.SameUser())` alongside `server.WithName("research")`. Once `Run` is ready, an independently started Go program under the same user and Alloy home can call `node.New(node.Config{Name: "reviewer", ServerName: "research"})`. It needs no project registration or separately provisioned token.

`Run` reserves the name, serves on loopback and publishes a protected binding before readiness. Shutdown withdraws it before closing the server; a crashed publisher's record is rejected and a successor can take over the name. Recreate nodes and native clients after any restart: the endpoint may change and the binding's credential always rotates.

Trusted readers of the binding get full resource access. For a less-trusted worker, register a scoped client with `AddClient`, give it an explicit URL and token, and run it where it cannot read the binding or private state. Both modes can serve clients on the same server. Keep same-user listeners private. See [security boundaries](security.md#current-access-modes) for the trust model.

## Experimental CLI server definition

A definition describes the CLI daemon's desired configuration. The daemon runs a specific accepted revision. Separating the two lets a user review and version a definition without deploying every edit or checking secrets into source control. See the [complete example](../cmd/alloy/README.md#example-server-definition).

### Reading a server definition

Suppose a research worker needs both a model and access to notes. This complete `server.json` describes those connections and a reusable Codex profile:

```json
{
  "schema_version": 1,
  "name": "research",
  "access": { "mode": "same_user" },
  "resources": {
    "writer": { "use": "alloy.openai" },
    "notes": { "kind": "mcp", "endpoint": "https://mcp.notion.com/mcp" }
  },
  "harness_profiles": {
    "review": {
      "provider": "writer",
      "mcp": ["notes"],
      "codex": { "model": "selected-model" }
    }
  }
}
```

`writer` selects the OpenAI preset and its managed API key. `notes` selects native MCP negotiation, which can require OAuth setup. `review` brings them together without copying either credential. Replace the illustrative model ID with one available to your account. A program can resolve `writer` directly for a single request, or resolve `review` to run a harness with access to both connections.

The `same_user` setting enables broad local resource authority. CLI lifecycle control uses its own local credential; it cannot manage an embedded server by discovering its resources.

### Definition ownership

- **Authentication** describes credential acquisition/renewal, method, source, and setup requirements. Inline declarations are the default, especially in Go embedding; optional named profiles enable explicit sharing. Compatibility depends on account, audience, scopes, and accepted credential type.
- **Resources** name typed connections, endpoints, auth references, and limits. Known adapters provide defaults and protocol policy; generic supported connections do not require a vendor-specific package.
- **Harness profiles** compose connections and native options. A recipe does not run a harness or create invocation authority.
- **Access policy** determines Alloy-side permissions, separately from upstream authentication. `same_user` selects broad local authority. Embedded servers can register scoped clients separately.
- **Private state** holds a stable random credential namespace and node registrations in `state.json`; the CLI control binding, snapshots, logs, locks, and the event database remain private beside the definition. Resource discovery uses a separate private directory under the user root. The generated `.gitignore` permits only `server.json` and `.gitignore`. Encrypted records live outside the definition; the OS credential store holds their encryption key. Copying only the definition does not copy identity or authority. Renaming a resource creates a different binding; changing its endpoint/method cannot silently reuse incompatible credentials.

### Validation and application

A definition goes through three stages. Each stage protects a different kind of state.

1. **Validate the candidate.** CLI edits and manual edits use the same offline compiler. The editor schema describes structure. Go validation also checks references, origins and adapter compatibility. Unknown or duplicate fields, nulls, unsupported versions or kinds, unsafe endpoints, incompatible auth settings, excessive nesting and files over 1 MiB fail validation. This step never contacts upstreams, renews credentials, installs dependencies or executes extensions.
2. **Record the desired state.** CLI writers serialize on the server operation lock and reject detected concurrent edits. Whole-file configuration replaces `server.json` atomically after validation. It leaves activation to an explicit apply, as do direct edits. Incremental commands restart a running daemon and leave a stopped server stopped.
3. **Activate one revision.** Apply validates and composes the candidate before stopping the current daemon. A private `launch.json` pins the child to that revision. A manual edit during startup becomes a pending change. Restart rotates local bindings. The CLI reports liveness separately from pending or invalid definitions, so an invalid file cannot prevent inspection or shutdown.

### Recovery after interruption

Only the installed default server has a supervisor. It shares the operation lock with CLI writers and setup. The last two accepted definitions live in `last-applied.json` and `previous-applied.json`. Crash and sign-in recovery use the last accepted definition, leaving unaccepted edits untouched. An initial launch without an accepted snapshot requires normal validation.

An explicit stop persists in `lifecycle.json`. Invalid private state or a changed server identity prevents recovery. Failed validation leaves the running daemon and snapshots intact. Activation can still fail after shutdown; the authored candidate remains available for [inspection and repair](../cmd/alloy/README.md#lifetime-and-deletion).

### Source and deployment state

Server definitions, node code, and optional artifacts can live in user-owned Git repositories, together or separately. Embedded applications retain their normal deployment process. Publishing a revision does not deploy it, and observing a node does not grant source-editing or deployment authority.

Source/artifact revisions, configuration, credentials, and runtime database state have different lifecycles. A source rollback does not undo delivered events, migrations, or external side effects. Keep secrets, event databases, and logs outside Git. Hosting, build/deployment automation, backup/restore, and compatibility/rollback mechanisms remain future work rather than a selected deployment framework.

## Registration and startup

The server resolves declarations in dependency order. A resource can refer to an existing authentication profile. A harness profile can refer to registered resources. Client grants are checked independently. Two resources that share credentials can therefore have different users and different capacity limits.

Registration validates configuration offline. Startup inspects local credential availability and reports warnings. A missing login affects the resources that need it; unrelated connections and event delivery can still work. This allows the server to come up unattended. Invalid configuration and essential listener failures prevent startup.

The server freezes registrations at startup. Local readiness means the listener is serving and, when same-user access is enabled, the protected binding has been published. The operator manages [external reachability](security.md#network-and-transport) independently of the [server lifecycle](sdk-reference/server.md#running-the-server).

## Service connections and access

Each gateway exchange involves two authorities. The client presents its Alloy credential to the server. The server then authenticates to the upstream for that resource. Keeping the two decisions separate lets one client lose access without rotating the credential shared by other clients. The cost is that the gateway sees the traffic and must be available for the request. See [native connection boundaries](security.md#native-connection-boundaries).

### Explicit no-auth upstreams

A public upstream still needs an Alloy grant. An explicit `none` declaration disables upstream setup and reports `not_required`. The gateway still strips caller credentials and enforces the endpoint and transport limits. Missing or corrupt credentials for a protected resource always fail closed.

MCP also supports protocol negotiation. A URL-only JSON registration selects this mode. It starts in `unknown`, where only a single unambiguous `initialize` request can pass without credentials. A matching successful JSON or SSE result establishes public access. A 401 requires OAuth setup, including when the endpoint was previously public. The gateway never replays that operation or follows a challenge into a browser. See [MCP setup choices](../mcp/README.md#choose-upstream-authentication).

## Common service and setup lifecycle

The [authentication reference](sdk-reference/authentication.md) covers inline declarations, shared profiles and trusted Go drivers. The JSON compiler maps built-in methods into those same Go registrations. JSON may select built-in policies such as the [OpenAI SIWC policy](sdk-reference/providers.md#sign-in-with-chatgpt); executable or operator-supplied Go bindings are not accepted from JSON. See the [HTTP/auth usage guide](../service/README.md) and [service API reference](sdk-reference/service.md). Keep these responsibilities distinct:

1. **Acquisition:** API-key entry, supported browser/OAuth flows, or another supported way to obtain authority.
2. **Source:** managed storage, an explicit environment reference, or a trusted Go integration.
3. **Application:** bearer or vendor headers, or custom request signing through a trusted Go driver.
4. **Setup metadata:** URLs and instructions that help users provision the required account/client/key.

Known-service adapters supply presets and policy over this foundation. They must reject unsupported combinations rather than imply that selecting a method makes an upstream support it.

### Unknown services and generic OAuth

An HTTP API or inference provider can use the shared authorization-code flow when it supports public clients and S256 PKCE. The operator approves an issuer or explicit endpoints. Discovery stays on the approved issuer origin, so a metadata response cannot silently expand the trust boundary.

The general JSON driver assumes a registered public client and a fixed loopback callback. A Go policy can instead authorize a server-issued client on an ephemeral loopback port and require signed identity, specific scopes, token rotation or an exact set of operations. This is how [Sign in with ChatGPT](sdk-reference/providers.md#sign-in-with-chatgpt) shares the OAuth engine while keeping its issuer and plan rules in the provider preset. See [OAuth policy](sdk-reference/authentication.md#oauth-policy) for supported constraints.

MCP must additionally identify the authorization server protecting the exact resource. A token for a REST API or another MCP audience cannot substitute for that authority. See [MCP discovery and authorization](#upstream-mcp-oauth).

### CLI-owned setup

For a running daemon, explicit setup uses separately authorized, five-minute local management sessions. The daemon owns credential changes and coordinated renewal; the CLI handles browser interaction and protected input. The management session keeps consent URLs and secrets out of daemon logs and ordinary inspection. Ordinary requests never open browsers or prompt. See the [CLI login, status, and logout workflow](../cmd/alloy/README.md#resource-login-status-and-logout).

### Alloy-owned renewal and availability

Managed OAuth declarations renew supported credentials under the store's coordinated load/refresh/save lock, validate replacements, and persist rotations before use. During browser login, the shared HTTP/provider OAuth engine (including Sign in with ChatGPT) releases the credential-record lock before consent and reacquires it before saving. If the record changed during consent, login refuses to overwrite it. MCP OAuth holds the credential-record lock through browser consent. External sources/backends must make renewal ownership explicit.

Transient network/upstream failures preserve saved authority and remain distinguishable from a real re-login requirement. Revoked consent, expired/revoked refresh authority, changed required permissions, or an upstream with no renewal mechanism can still require explicit setup. Background renewal policy remains to be designed; inspection stays side-effect-free.

## Harness options compose approved capabilities

A [harness profile](sdk-reference/harness.md) selects a provider, optional MCP connections and one set of Codex or OpenCode options. Registration resolves each reference. Resolution checks grants for the profile and each dependency so a profile cannot bypass provider or tool access controls.

Resolution returns native settings. The caller chooses a workspace, launches the harness and owns the session. See the [harness guide](../harness/README.md).

## Server request processing

### Shared HTTP gateway

One engine serves HTTP, provider and MCP traffic. Connection resolution checks whether the client may use the named resource. Every native request goes through a second authorization check, including requests made with settings resolved before revocation. The client keeps its Alloy credential; upstream credentials stay on the server.

```mermaid
sequenceDiagram
    participant N as Native client
    participant S as Alloy server
    participant G as Shared gateway
    participant A as Auth adapter
    participant U as Registered upstream
    N->>S: Request with Alloy token
    S->>S: Check grant, expiry and revocation
    S->>G: Authorized request and resource
    alt Resource at capacity
        G-->>N: 503 before upload or authentication
    else Slot available
        G->>G: Admit session if needed and bound upload
        G->>G: Route, remove caller authority and apply policy
        G->>A: Prepared request and independent body reader
        A-->>G: Apply credentials or report failure
        G->>G: Verify destination, method and protected fields
        G->>U: Send native request
        U-->>G: Status, metadata and body
        G->>G: Observe auth result and filter metadata
        G-->>N: Stream supported response
        G->>G: Release capacity
    end
```

The server rejects unauthorized or ungranted requests before admission. Each registration has its own slots across all clients, including when two registrations use the same auth profile. A slot covers upload, authentication and streaming. Completion, failure and cancellation release it. The gateway buffers only the bounded upload and flushes streamed output incrementally.

Upload buffers and transport state consume memory for each admitted exchange. Long streams keep their slots, so a busy stream can reduce available capacity for other work on the same registration. At capacity, new requests fail immediately. See [HTTP and provider limits](sdk-reference/service.md#limits) and [MCP limits](sdk-reference/mcp.md#limits).

**Request preparation.** The gateway strips caller authority and discards request trailers. Resource policy runs before credential application. The adapter can read the bounded body independently of forwarding. The engine checks the method, destination and framing after authentication; MCP also protects its exact URL and protocol metadata. An authentication failure prevents forwarding. Ordinary traffic never prompts, opens a browser or triggers an application-level replay.

**Responses.** The gateway suppresses upstream informational headers, rejects protocol switches and redirects, and filters response metadata before exposing it to clients. It handles downstream `Expect: 100-continue` during upload. Gateway and transport errors are sanitized. Native response bodies are opaque and can contain sensitive data.

### Native HTTP gateway behavior

The server routes a safe client path beneath the configured base URL. CONNECT, upgrades, browser-origin requests and traversal-style paths are rejected. Supported bodies, queries, status codes and streams retain their native meaning. Generic HTTP strips common credentials, cookies and forwarding identity. Declare vendor-specific restrictions explicitly: for example, Google removes `key`, `access_token` and the caller's billing-project header. Preset restrictions survive operator overrides.

HTTP and provider adapters may apply signed queries. Response cookies, challenges and hop-by-hop fields are removed from final headers and declared or late trailers. Supported trailers pass through. A native client's own timeout may end a stream earlier: the [Go provider client](sdk-reference/providers.md#connection) has a one-minute limit.

### Verification and inspection

`AuthStatus` inspects local credential availability. `VerifyAuth` performs a separate, explicit GET or HEAD for one configured HTTP or provider resource. It shares request preparation, authentication and destination enforcement with forwarding. It has a ten-second deadline, no redirects and no gateway slot. Only the status contributes upstream evidence.

Successful setup also checks configured operations. A candidate managed key must pass every affected check before replacing a shared key. Probe failure cannot roll back an OAuth refresh. Ordinary 401 and 403 responses can update evidence without retrying the request. Evidence belongs to the resource and effective credential, even when setup is shared. See [verification states](sdk-reference/service.md#request-policy-and-verification).

### Native MCP connection gateway

MCP uses the same distinction between Alloy authority and upstream authority, but a separate protocol adapter. Nodes use POST/GET/DELETE at one Streamable HTTP endpoint for both HTTP and stdio registrations; Alloy does not catalog tools, merge catalogs, or dispatch tool methods itself. Upstream servers execute tools, and clients retain native MCP behavior within the supported transport.

```mermaid
flowchart LR
    Local[Node / local harness] -->|Alloy URL and bearer credential| Gateway[Alloy MCP gateway]
    Hosted[Hosted consumer] -->|Published HTTPS URL and Alloy credential| Proxy[Operator HTTPS proxy]
    Proxy --> Gateway
    Gateway --> Access[Check connection grant and client-bound session]
    Access -->|stdio| Child[One process per session]
    Child -->|JSON-RPC over pipes| Gateway
    Access -->|HTTP| Auth[Map session ID and apply upstream auth]
    Auth --> Upstream[Fixed MCP upstream]
    Upstream -->|Native JSON / SSE responses| Gateway
```

For hosted MCP, configure a node with the trusted HTTPS origin and a dedicated token granting only the required MCP connection. Resolve it with `MCP` and pass the endpoint and token to the hosted consumer. It receives all grants on that token.

For a [stdio command](../mcp/README.md#run-a-stdio-server-from-go), Alloy launches a child on the server only after grant checks and a valid initialization request. A random session ID binds the process to its client. The bridge routes replies by JSON-RPC ID and delivers server requests and notifications over an open GET stream or active POST. The default limit is 16 sessions per registration, including pending starts. Termination, revocation, expiry and shutdown stop the child. See [stdio lifecycle](sdk-reference/mcp.md#stdio-lifecycle).

For HTTP upstreams:

- **Messages:** preserve JSON-RPC bodies, request IDs, protocol negotiation headers, JSON/SSE, SSE IDs/`Last-Event-ID`, and native `Mcp-Method`, `Mcp-Name`, and `Mcp-Param-*` headers. Arbitrary caller headers, credentials, cookies, forwarding identity, queries, and trailers are not forwarded. After authentication, the gateway checks that the exact destination, HTTP method, and protected headers (including any translated session ID) are unchanged. Adding, deleting, or replacing protected metadata fails with 502 before upstream contact. Native resource/elicitation URLs are not rewritten or automatically brokered.
- **Sessions:** replace upstream IDs with random gateway IDs bound to client and connection. Unknown, foreign, expired, or invalidated sessions return 404. An upstream ID change fails closed; successful DELETE/upstream 404 removes the mapping. Sessionless upstreams remain sessionless. Mappings are in memory and disappear on restart; expiry does not issue upstream DELETE.
- **Streaming/cancellation:** flush incrementally and propagate HTTP cancellation/shutdown. MCP cancellation notifications pass through as native messages; canceling HTTP is not a promise that upstream work stops. Existing admitted calls/streams can finish after revocation or mapping expiry.
- **Response metadata and failures:** suppress upstream informational responses and all response trailers. Allow only supported final transport headers, with session IDs translated as above. Reject redirects/upgrades, queries, and invalid session headers. Upstream 401 becomes sanitized 502; other supported native errors pass through.
- **Admission:** defaults are five-minute exchanges, 1 MiB buffered uploads, 64 concurrent exchanges, 1024 session mappings, and 30-minute mapping lifetime from creation. Sessionless traffic also reserves capacity while admitted. Full capacity returns 503 without retries; expiry requires native reinitialization, not gateway replay.

Per-tool grants, content filtering, output-size caps, fairness/rate/spending quotas, legacy HTTP+SSE, browser access, and downstream OAuth are not implemented. Tests cover native Go SDK JSON/SSE, stateful/sessionless exchanges, protocol versions `2025-11-25` and `2026-07-28`, and gateway isolation/cancellation/limits—not every native feature or harness. See [MCP settings](sdk-reference/mcp.md) and [native usage](../mcp/README.md).

### Upstream MCP OAuth

`mcp.Authorization` declares explicit login and request-time authentication under `mcp.Config.Auth`. Construction performs no I/O. Login discovers resource metadata and an approved issuer; a separate-origin issuer must be explicitly selected. Metadata overrides stay on the resource origin, authorization/token/registration endpoints on the issuer origin, and redirects/environment proxies are rejected. Issuer discovery tries path-inserted OAuth metadata, path-inserted OpenID configuration, then issuer-path-appended OpenID configuration when preceding documents are absent.

Explicit login uses a public client, dynamic registration or configured client ID, S256 PKCE, random state, and a one-use host-checked loopback callback with a five-minute login deadline. The setup caller owns browser opening; consent URLs are not daemon log or inspection fields. Registration and its exact callback are persisted before consent for reuse. Upstream identity fields are assertions, not verified OIDC identities.

Records bind the resource/account to issuer/client/scope settings; incompatible settings fail rather than overwrite authority. Startup inspects local state without refreshing. Requests load or refresh under the store lock and save rotations before use. A terminal invalid grant clears dead token authority while retaining registration for explicit login; transient/malformed upstream failures preserve saved tokens. There is no request-driven browser or automatic operation replay. Optional introspection is an explicit-login check. See [OAuth fields](sdk-reference/mcp.md#upstream-oauth) for supported configuration and lifetime constraints.

Notion is [alpha configuration](../examples/alpha/README.md#notion-hosted-mcp), not a separate public vendor package. Historical live Notion validation exercised the earlier vendor-specific flow; current generic discovery/registration flows are covered by mock OAuth tests. Legacy records are not silently migrated into the resource-bound format.

## Event coordination and storage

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

Inbox ownership follows the registered scoped client or a label within the shared local domain. Two instances with the same owner and subscription compete for one lease. A local app and a scoped worker named `worker` can each subscribe as `jobs` and receive independent deliveries. Earlier databases require [explicit attribution](../server/README.md#recover-an-unversioned-event-store) when subscriptions exist.

A named Go server opens its database under the OS user config directory by default. Reusing its alias, storage namespace and Alloy home reopens the same local state. `WithStorageNamespace` overrides the default namespace for both events and managed credentials; `SetEventStorePath` overrides only the event path. [Choose explicitly](../server/README.md#choose-durable-storage) whether to keep an older shared database or start an isolated one. No history is copied. The CLI continues to use its private project namespace and database.

Each database has one live owner. SQLite uses WAL/full synchronous writes with a process lock; this does not imply tested recovery from every filesystem/power-loss failure. There is no automatic pruning or payload encryption. Optional selected-subject logging records IDs/subjects after commit, not a delivery journal.

The server leases deliveries and records acknowledgments/failures; unfinished leases become eligible for redelivery after expiry/restart. The consuming program runs handlers and owns external side effects. See [node-side delivery flow](node.md#event-delivery-flow) and [exact lease/retry contracts](sdk-reference/node.md#durable-events). Retention, replay tooling, keyed sharding, and managed worker activation remain future design.

## Internal implementation boundaries

- `server/` resolves grants, binds authentication profiles and coordinates setup. `auth_binding.go` validates every consumer before reuse; `auth_methods.go` constructs the driver. `http_connection.go` registers HTTP and provider connections and keeps per-resource evidence.
- `internal/http/gateway` runs one exchange engine. `internal/http` supplies outbound transports, shared request preparation, key and OAuth/OIDC mechanics and probes. `internal/provider/presets` supplies provider defaults and policy, including OpenAI SIWC.
- `internal/mcp/proxy` owns MCP method and metadata policy, session admission and translation. `internal/mcp/stdio` owns process execution and bidirectional message routing. `internal/mcp/auth` owns discovery, resource-bound authorization and native negotiation.
- `credentials` exposes locked records. `internal/credentialstore` provides encrypted persistence. `internal/events` coordinates deliveries, `internal/nodesession` handles the optional handshake and `internal/wire` defines the private protocol. Dependency checks live in `internal/architecture`.

## Proposed capabilities

A profile currently returns settings to a caller. The proposals below explore what else a user might want to share: a task that can be invoked, reusable instructions, or a service available only on a particular host. None of these proposals adds a resource kind to today's definition.

### Callable agent execution

**Future direction, not implemented by profile resolution.** A callable agent is an execution capability with a selected host, runtime identity, dependency/workspace access, and a run/session lifecycle. It should expose progress/streaming, results, cancellation, and coherent disconnection/recovery to both connected local interfaces and headless nodes. The UX goal is remote execution that feels local, not just generated launch configuration.

Adapt a harness's native server/client boundary where available, including OpenCode's. For harnesses without one, use a supported SDK/process interface behind a suitable runtime/session adapter. Test native-client compatibility per adapter/version rather than promise that arbitrary clients attach unchanged. The existing local relay examples are not a general remote-agent service.

Run/session identity and ownership, persistence, idempotency, time/resource limits, cancellation, reconnection, and result retention remain to be designed; no transparent migration or exactly-once execution is implied. Host-local endpoints and workspace paths refer to the execution host, not the caller's machine. A disconnected host is unavailable, not permission to silently relocate or replay work. Credentials stay where consumed unless explicitly delivered. Pairing/placement remain [architectural questions](architecture.md#pairing-direction), and invocation/dependency permissions remain [separate boundaries](security.md#proposed-service-authentication-and-remote-provisioning).

### Host capabilities

Nodes should eventually be able to request explicitly approved shell access on a selected server or node machine. That is separate from an ordinary program's direct OS access and is not granted by pairing or an agent profile. The execution/approval/isolation mechanism remains open.

Service-specific CLI operations are also deferred. Shared account setup does not make HTTP, MCP, and CLI tokens interchangeable. Any implementation must identify the execution host and credential ownership, preserve the user's existing configuration, and distinguish narrow supported operations from general shell authority. No CLI adapter catalog or execution protocol is selected.

### Skills and existing configuration

Skills remain proposed named, versioned instruction/artifact resources that profiles can reference. Support both Alloy-managed copies and explicit local file/directory references. Local references remain host-local, not automatically available to a remote harness; storage layout, update/version semantics, and delivery remain open. Loading a skill must never run its scripts or grant permission.

### Executable extensions and later resource kinds

Built-in declarations already cover common headers, sources, setup URLs and supported OAuth flows. Custom code is for genuinely unsupported behavior such as a company's token exchange or an organization's secret service. Prefer native MCP for custom tools rather than invent a general plugin framework.

An integration may live beside `server.json`, for example under `extensions/company-auth/`, or be an installed artifact referenced explicitly. This is not an auto-loaded directory convention. Package related behavior together instead of requiring one executable per callback. A future scaffold/small SDK should hide protocol, cancellation, and error plumbing so authors implement integration behavior.

The versioned invocation protocol, supported languages/packaging, process ownership, and scoped secret handoff need concrete integration tests before design is settled. Inspection must not execute code; a reference must not install dependencies or let an extension grant itself access. In Go embedding, the same custom behavior can use ordinary in-process callbacks or an injected credential `Store`, without a subprocess. See [credential backends](security.md#credential-sources-and-backend-extensions).

Later resource kinds such as callable agents, skills, and gRPC services need their own adapters and lifecycle design, not speculative registration APIs here. Connecting an existing local model endpoint is distinct from managing the model process. Placement and provisioning remain [architectural questions](architecture.md#distribution-and-open-decisions).
