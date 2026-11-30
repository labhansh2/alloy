# Product and architecture

**Status: current implementation summary followed by explicitly proposed architecture.** The [product vision](vision.md) defines Alloy as an engine for a growing personal intelligent system. The [current SDK specification](sdk.md) describes the implemented local Go slice. SDK-led server construction, ordinary connected nodes, and native capabilities are the direction; broader event delivery, manifests, execution modes, storage, and remote transports below remain proposals. The Alloy MCP interface for existing agents is distinct from upstream MCP resources.

## Current implementation

- **Local Go server:** code-first setup, a loopback listener, provider/MCP/client registration, upstream authentication preflight, explicit provider login, and shutdown/readiness APIs. Optional MCP-only HTTPS publication uses a separate ingress and an explicitly enabled tunnel; provider routes and node sessions remain local. See [tunnel boundaries](../tunnel/README.md).
- **Go nodes:** ordinary programs with optional handshake-only WebSocket sessions. Provider/MCP access uses independent authenticated HTTP requests and needs no persistent node session.
- **Native provider gateway:** OpenAI, Gemini Developer API, and Anthropic integrations configure native Go SDKs. Requests pass through Alloy, which checks provider-wide client grants and applies server-owned upstream authentication. The model runs upstream; application code and tools stay on the node.
- **Native MCP gateway:** one Streamable HTTP upstream per named connection, connection-wide grants, server-owned authentication, and client-bound session IDs. Existing remote deployments require no Alloy-hosted upstream process. Native clients use tools, prompts, resources, and supported protocol features without Alloy method wrappers. Generic `mcp.OAuth` supplies explicit upstream browser login and managed refresh, with Notion configured in alpha; stdio bridging and downstream OAuth remain unimplemented. See [the compatibility contract](sdk.md#native-mcp-connection-gateway).
- **Credentials:** operator-provisioned Alloy client tokens are hashed in an in-memory registry, with optional expiry and revocation. Public encrypted local credential-storage primitives exist; OpenAI manages saved credentials, while Google/Anthropic use server environment keys. This is not a general vault service or issuance API.
- **Durable node events:** Go nodes publish and subscribe over authenticated loopback HTTP. Alloy stores event history and per-subscription delivery state in SQLite; handlers run in the subscribing node. See [the SDK event contract](sdk.md#durable-events-between-go-nodes).
- **Not implemented in this slice:** remote or browser event delivery, administrative HTTP APIs, managed runners, remote enrollment/TLS, helpers, scoped key generation/delegation, other-language SDKs, or validated Codex SDK integration.

The gateway is a content-visible availability/bandwidth dependency. It buffers bounded request bodies and forwards streamed responses; native API compatibility does not imply every SDK feature works. See [current request flow and limits](sdk.md#provider-access-and-request-path), [server setup](server.md#implemented-first-slice), and [node lifecycle](node.md#implemented-first-slice-standalone-go-node).

**The remaining sections describe proposed architecture, not additional implemented guarantees.** The selected default for future helper enrollment is identified separately below; its mechanism is not implemented.

## Mental model

- **Server**: the authoritative coordinator for one Alloy instance: registry, policies, resource broker, job routing, state and audit. The server can host normal nodes, but its control plane is not just another node.
- **Node definition**: an ordinary program with optional declarative metadata for requested capabilities, handlers, and execution requirements. A manifest or `.agents/nodes/` layout is one possible authoring style, not a requirement. Future registration/binding is separate from execution and granting access.
- **Node instance**: one running participant. Distinct server-recognized installation identities and competing subscription workers are proposed; today's node name is metadata and its registered Alloy token supplies client authority.
- **Capability**: an explicitly configured named connection, operation, or artifact. The proposed families are provider connections, MCP connections, harness connections, approved operations, knowledge/configuration artifacts, and data/workspace access. Provider and MCP registrations are implemented; the other families and a common discovery/descriptor API remain proposals. Registration does not grant access or execute code. Keep native connections distinct from MCP's own resources, and retain kind-specific configuration and native execution APIs rather than a universal capability execution wrapper.
- **Harness configuration**: a composition of approved connections and native options, not another inference router. It can reference provider access, MCP gateways, skills, and a workspace while preserving the harness's own session, tool, and execution APIs. See [server composition](server.md#harness-options-compose-approved-capabilities).
- **Execution location matters**: distinguish server-exposed access from node-local execution. A server-executed operation uses its configured host identity; a native gateway connection may forward authorized requests to an upstream service without moving a node-local harness or workspace. A node-local service runs in the node's own environment (for example, watching project files or invoking a local tool). Each has its own host, identity, permissions, and availability. Directories, remote workspaces, and tunnels require explicit access semantics; references alone do not move data or execution.
- **Event**: a fact published under a typed subject. Each matching logical subscription receives its own delivery. **Job**: a delivery to one logical subscription, processed by one of its competing instances. An event can produce zero or many jobs.
- **Host runner**: an optional process on a machine that starts and supervises assigned nodes. A self-managed remote node may connect without granting the server power to execute arbitrary code on its host.

Proposed components and transport paths (not a diagram of the current SDK):

```mermaid
flowchart LR
    Admin[CLI / SDK admin] -->|Authenticated control API| Server
    GoNode[In-process Go node] -->|Channels| Server
    Local[Supervised local process] -->|Local socket| Server
    Remote[Remote node] -->|Outbound TLS| Server
    Device[Small device] -.->|Optional future gateway| Gateway

    subgraph Server[Alloy server]
        Registry[Registry]
        Policy[Policy]
        Broker[Broker]
        Gateway[Resource gateway]
        Registry --- Policy
        Policy --- Broker
        Broker --- Gateway
    end

    Gateway --> Resources[Credentials / MCP / API]
```

In the intended design, one server is an administrative boundary with its own identity, data directory, keys, policy and namespace. Separate servers should not implicitly share credentials or state. Remote server identity must be verified even on trusted networks. The current SDK has no persistent server identity or remote TLS, and legacy OpenAI account storage is user-profile scoped rather than automatically isolated per server; see [credential-storage boundaries](../credentials/README.md#openai-compatibility).

## Proposed boundaries and tradeoffs

1. **Central coordination first**: proposed publishing, subscription changes, durable acceptance, resource authorization and audit go through the server. Do not make every node a server in v1: decentralized trust, discovery and revocation complicate the basic product. Node-provided resources can follow explicitly approved server-configured capabilities. Current provider grants cover a configured upstream's supported HTTP operations, not fine-grained operation restrictions.
2. **Separate definition from binding**: code/declarative metadata requests capabilities, not a fixed server credential. A future command such as `nodes add` could bind a definition to a server and review requested capabilities. A manifest is optional; runtime configuration selects the server, and credentials are never checked into the project. Multiple environments may bind the same definition differently.
3. **Secure functionality, not identical environments**: SDK operations look consistent across placements, but binaries, local filesystem, OS, network, credentials and trust do not. Host-local operations explicitly name their execution host. An offline node cannot use an online server resource.
   Server resources and node-local services are separate concepts: brokering a server resource does not move node work onto the server, and a node-local service does not automatically gain server credentials. A node may compose both, subject to explicit grants.
4. **Transport is an implementation detail; semantics are not**: the engine chooses an eligible transport based on placement, policy and delivery mode, not an unmeasured claim that one is always fastest. User overrides are diagnostic/advanced and cannot weaken required guarantees.
5. **No ambient authority**: registering a node does not grant access to all server resources, shell commands, other nodes or the host's credentials. In-process nodes are trusted as server code, not isolated tenants.
6. **Native protocols over universal wrappers**: registry/discovery, authentication, and authorization can be shared without forcing inference, MCP, filesystem access, and tunnels through one protocol or the event broker. Prefer native clients and pluggable server-side authentication; add protocol-specific enforcement only for controls Alloy actually supports. Future path/placement optimization cannot weaken authority, change semantics, or silently relocate work.

## Proposed access delegation and machine enrollment

Two planned onboarding paths should share server-enforced delegation policy:

1. **Portable workload credentials:** an interactive command such as `alloy key-gen` selects configured accounts/capabilities for a worker or CI job, with explicit grants, lifetime, and independent revocation. Exact issuance and job-use semantics remain open.
2. **SSH-assisted helper enrollment:** the original server host or an authorized primary machine SSHs into the target machine to provision/configure its helper and arrange a distinct identity with approved grants.

**Selected default: the target connects directly to the original server.** The provisioning primary machine is not in the runtime request path and may go offline after enrollment. Routing through that machine may be an explicit optional mode, with its added trust/availability dependencies disclosed; it is not the default or a silent fallback.

SSH access is not Alloy delegation authority, and permission to use a capability does not imply permission to grant it to another machine. Neither flow copies the primary machine's credential or upstream provider login. Secure remote connectivity, issuance, helper lifecycle, and enrollment exchanges still need implementation. See [delegation policy](security.md#proposed-interactive-key-issuance-and-delegation) and [helper provisioning](runtime.md#proposed-ssh-assisted-helper-enrollment).

## Developer experience sketch

Command-line workflow sketches now live in [CLI](cli.md): server lifecycle, node registration/run, resource setup, interactive credential issuance, and SSH-assisted authorization. They are proposals, not implemented commands. SDK-authored servers remain first-class; optional declarative setup does not make YAML or a manifest mandatory.

Optional illustrative node manifest, not a current parser or mandatory node format:

```yaml
apiVersion: alloy.dev/v1alpha1
kind: Node
name: watch-deployment
runtime: python
entrypoint: main.py
subscriptions:
  - subject: deploy.requested.v1
    delivery: durable
publishes: [deploy.finished.v1]
resources:
  - name: deploy-api
    operations: [deployment.read, deployment.create]
```

In this proposal, manifest requests are not grants. Installation would pin source/lockfiles; registration would record a definition digest and approved permissions. Changed permissions or code require review according to policy. Sketches for a common handler model, not current SDK methods or final signatures:

```go
node.On("deploy.requested.v1", func(ctx alloy.Context, job alloy.Job) error {
    // ctx.Resources().Call(...) and ctx.Publish(...) are policy checked.
    return nil // SDK acknowledges only after successful return
})
```

```python
@node.on("deploy.requested.v1")
async def deploy(ctx, job):
    await ctx.publish("deploy.finished.v1", {"id": job.data["id"]})
```

```ts
node.on("deploy.requested.v1", async (ctx, job) => {
  await ctx.publish("deploy.finished.v1", { id: job.data.id });
});
```

No assumption of transactional coupling between a handler's publish and acknowledgement: duplicates and missing downstream events are possible on crashes. Supply an explicit transactional outbox only when implemented; application side effects need idempotency keys.

## Proposed messaging contract

The following is a candidate contract if these delivery modes are adopted, not a promise that Alloy will implement both modes or their mechanisms before a useful local system. Decide required guarantees with a real scenario first.

The envelope includes protocol version, event ID (UUID/ULID), subject and schema version, producer identity assigned/verified by server, timestamp, content type, payload, correlation/trace and causation IDs, optional expiry and idempotency key. Deliveries additionally carry subscription ID, attempt, lease/deadline and delivery ID. Bound payload and metadata sizes; store large objects separately and reference them. JSON is the first application payload format; an optional schema registry and binary payloads can follow. Never use a client-supplied source field for authorization.

- **Ephemeral**: accepted into bounded memory; no recovery after process crash, at-most-once per attempted delivery, no replay. Slow subscribers may be rejected/dropped according to an explicit policy; expose the outcome. Suitable for telemetry and disposable local notifications.
- **Durable**: publish succeeds only after the event and its per-subscription deliveries are committed to durable local state; subscriptions are matched at acceptance time. Each delivery is leased to one instance and acknowledged after success. Lost leases/restart trigger retry, so delivery is at least once, not exactly once. TTL, bounded attempts, exponential backoff with jitter and dead-letter inspection/replay are configured per subscription. Disk-full and queue-full reject publish; no silent downgrade to memory.
- **Fan-out and workers**: distinct logical subscriptions each get a copy; replicas of one subscription compete. The initial model does not promise ordering; handlers must tolerate concurrent and duplicate delivery. Add partitioned ordering only with defined key, concurrency, retry and failover semantics.
- **Offline nodes**: durable deliveries wait subject to retention/quotas; ephemeral events are lost. Backpressure is bounded per subscriber and globally; one blocked subscriber must not stall routing to others. Publishing receipts report accepted/rejected, not completed work.
- **Failures**: ack after side effect can duplicate it; ack before side effect can lose it. Support stable idempotency keys, document external-service limitations, and expose delivery attempts. A server restart must recover committed deliveries; a node crash must release/expire leases. Cancellation and timeouts must not be represented as successful completion.

## Proposed transport policy

This section preserves an earlier gRPC/protobuf proposal for evaluation, not a selected canonical transport. The current local SDK uses WebSocket for handshake-only sessions and independent HTTP for provider access and node event delivery, without automatic transport selection or reconnection. Broader remote/event transports remain open; prototype work is separate evidence.

Candidate protocol: versioned protobuf messages and gRPC bidirectional streaming over TLS for remote nodes; a Unix-domain socket on supported local systems (and a separately designed Windows local transport). gRPC's streams support flow control and multiplexing, but reconnect, application-level ack, replay, queue limits and auth remain Alloy's responsibility. Connections would originate from remote nodes, so NAT usually needs no inbound node port; server discovery and reachability are still required.

For trusted in-process Go nodes, bounded channels avoid serialization and network syscalls. The same broker, authorization decision, schema validation, quotas, and durable commit/ack rules must apply; the channel is a delivery adapter, never a bypass. Only ephemeral local messages can bypass persistence, and only when explicitly configured. A remote resource call still passes through the resource gateway. Python/TypeScript run as processes in v1; no claim of cross-language in-process channels. Same host does not imply same process or trust.

Local peer credentials/socket permissions are defense in depth, not a substitute for application identity, especially with containers or shared user accounts. Remote connections use verified TLS; a resource-sensitive session authenticates the node. If a transport becomes unavailable, reconnect with exponential backoff and resume outstanding durable deliveries; do not silently change semantics or trust. Connection negotiation exchanges protocol versions, capabilities, limits and instance identity, rejects incompatible peers, and reports the selected path through status/metrics. Compression is opt-in above a measured payload threshold, never assumed beneficial.

NATS/JetStream is a credible later backend for larger deployments; it adds operations and its own security/retention model. MQTT can be a later constrained-device gateway. WebSocket remains a candidate for broader remote/event transport as well as its current local handshake role; the earlier gRPC-first sketch does not supersede the implemented slice. Shared memory, direct peer-to-peer, QUIC and automatic fastest-path benchmarking are future experiments, not MVP requirements. Any alternate transport must pass the same conformance suite.

## Earlier repository assessment and migration proposal

The inventory below is a historical planning snapshot, not a fresh implementation audit. Use prototype notes and current source to establish what works today; the root README is now a product entry point, not a task list.

At the time of that assessment, `engine/dispatcher.go` provided typed subject subscriptions, per-logical-node worker channels and fan-out copies, alongside legacy source routing. `engine/engine.go` registered nodes/subscriptions, injected Go services and listened on `:8080`; poll/webhook/tunnel code supplied integration experiments rather than authenticated remote access. The dispatcher lacked persistent acknowledgement/leases, capability checks and a cross-language protocol; a blocked destination could delay routing. These are historical paths and observations, not a current file inventory. The old stub-command and README task-list descriptions no longer describe today's repository. Consult [prototype notes](README.md#prototypes) and the [current SDK specification](sdk.md) instead.

The earlier migration suggestion was to extract tested routing/envelope interfaces, retain a trusted in-process adapter temporarily, and replace typed-event paths before deprecating legacy routing. That is historical guidance, not a selected current migration sequence. Any reused code still needs shutdown, cancellation, crash, and backpressure review; an existing listener/tunnel is not evidence of secure remote access.
