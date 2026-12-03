# Runtime, helpers and deployment

**Status: candidate runtime design.** The [vision](vision.md) preserves ordinary connected programs and starts with an SDK-authored local server. Managed execution, optional manifests, runners, additional languages, and remote transports remain proposals. The local SDK already stores durable events; helper and enrollment flows are not implemented. Existing applications need not surrender their lifecycle to Alloy. See [current SDK specification](sdk.md) for the implemented local slice.

See [deployment research](research/deployment-research.md) for current platform constraints and the proposed local-first, optional cloud-deployment experience. Embedded SDK integrations remain part of their user's existing deployment; standalone nodes and the Alloy server have separate hosting requirements. This document's broader runtime and durability plans are proposals, not prerequisites for the current prototype.

This document owns process lifetime, helper/local-resource behavior, provisioning, environments, and hosting. Command syntax and terminal interactions belong in [CLI](cli.md); grants and delegation rules belong in [security](security.md).

## Background server and helper processes

**Partially implemented: local CLI daemon; supervision and helpers remain proposals.** On macOS/Linux, first CLI use creates and starts a detached, empty SDK server under `~/.alloy/<name>`. It survives the invoking terminal and has explicit authenticated start/status/stop controls, per-instance locking, and private runtime state. Existing stopped instances stay stopped when listed. It is not an installed boot service and has no automatic crash restart. See [implemented CLI lifecycle](cli.md#implemented-personal-local-servers). Separate these roles:

- **Authoritative server:** owns configured capabilities, upstream authentication, and access policy. Its availability is required for server-mediated operations.
- **Machine helper:** maintains that machine's approved connection to the selected server and offers explicitly supported local integration surfaces. It is not automatically another authoritative server, an administrator, or a host runner.
- **Host runner:** optionally starts/supervises deliberately assigned nodes. Installing a helper must not implicitly give it permission to execute arbitrary projects.
- **Local node/application:** ordinary code on the machine, with its own lifecycle and explicit permissions. It may use a helper integration or a direct authorized server connection where supported; helper installation must not make every local program privileged.

An explicitly installed background service or remote helper remains future work. Service-manager integration and boot persistence remain open; the CLI's current detached-process controls do not imply supervision. Status distinguishes observed daemon liveness, foreground CLI-owned node processes, resource authentication, and node handshakes; none alone proves capability readiness. Foreground node launches hold private per-run leases, allowing process presence to remain visible without an SDK handshake. Missing process/session observations mean unknown or unobserved, not proof that independently managed code is stopped. See [CLI process-tracking semantics](cli.md#foreground-node-execution).

### Local resource access and streaming

A helper may offer local-facing MCP, a credential-helper interface, or a provider-specific proxy for approved remote capabilities. The interface should show the selected server/account and avoid repeatedly hand-configuring every supported local tool. Endpoint discovery and native configuration changes need explicit approval; interfaces and transports are not selected yet.

- **Local interface is not local execution:** an inference request may travel through the helper to the authoritative server and provider, while the harness, tools, and workspace stay on the local machine. Other resources must identify their own execution host.
- **Preserve supported streaming:** a future helper should relay output incrementally, propagate cancellation/disconnection, and respect deadlines/backpressure rather than buffer a whole response. This is an acceptance direction, not universal protocol/stream compatibility. Current gateway behavior is specified in [SDK](sdk.md#native-http-gateway-behavior).
- **No ambient local authority:** sharing a machine or loopback port must not grant all helper capabilities to all local processes. Local authentication/permissions and per-consumer grant enforcement need design.
- **Credential brokering is integration-specific:** prefer keeping upstream secrets at the server. Where native tools require local credentials, any scoped credential materialization must be explicit; local process/user access remains a threat boundary.
- **Disconnection is visible:** an offline helper/server or denied/revoked grant must surface as unavailable/denied, not silently switch accounts, bypass the server, or claim offline remote access. Reconnection, buffering, and recovery semantics remain open.

This helper-to-local-application path is separate from enrollment: by default, a remotely provisioned target helper connects to the original server, not through the primary machine that provisioned it.

## Definition, installation and execution

Proposed registration reviews a node definition and requested capabilities, resolves project-local paths, obtains approval, and records a binding; it is not permission to execute code immediately. Manifests are optional metadata, not a required node format. For self-managed remote nodes, the project remains on its host; installation/starting and enrollment are separate. A server-hosted runner may install and start a node only when the operator explicitly assigns it. Prefer content-addressed artifacts/digests and signed releases for remote distribution; do not assume a path on the server exists on another machine. See [CLI registration sketches](cli.md#proposed-server-and-node-workflows).

Today standalone Go nodes own their lifecycle, or users explicitly launch a known/path-addressed project with foreground `alloy node run <name|path>`. The CLI selects a unique project registration or the sole configured server for an unattached project without registering it; ambiguity requires selection or `--server`. It executes the optional `run.command` argument list in `node.yaml` and supplies the server binding through the environment; definitions remain server-independent. Creation and registration alone do not install or execute code. See [foreground execution and shutdown](cli.md#foreground-node-execution). An existing durable subscription accumulates deliveries while the node is offline, and the SDK can receive them when the program runs again. Pending work does not launch a process. Background supervision and event-driven activation remain runner proposals.

Node lifecycle: `registered → installed → starting → ready → draining → stopped`, with `failed` and `offline` conditions. A healthy process is not necessarily connected or ready. Runner reports PID/process identity, node/instance version, last heartbeat, last error and selected transport. Server stores desired state separately from observations. Restart with bounded backoff; stop starts draining, stops new leases, waits a grace period, then terminates and lets unfinished leases expire. On restart, recover durable jobs, not ephemeral state. Set CPU/memory/process limits where the OS supports them; document that process separation alone is not a security sandbox.

## Language support

SDKs should share protocol semantics, identity, cancellation, supported resource/event contracts and conformance fixtures. The local Go SDK and experimental [TypeScript HTTP node consumer](../sdk/typescript/README.md) now share a checked protocol snapshot; version negotiation and independently published packages remain future work. The TypeScript core is verified on Node.js, Bun and Deno, while its native Codex example uses Node.js. Supervised Python/TypeScript and embedded Go execution below remain proposals, not capabilities of the new client. Publish install instructions and examples; dependency locking and provenance are part of each node project.

- **Go**: an in-process transport for trusted embedded Go nodes remains a proposal. For supervised nodes build a binary at install time with pinned Go toolchain/modules or use a prebuilt platform artifact. Go source cannot be dynamically loaded as arbitrary portable plugins; source changes require rebuilding/restarting the host binary or running an external process.
- **Python**: use project metadata, lockfile and a per-project virtual environment; `uv` is a promising optional managed installer for Python versions and dependencies. Allow existing venvs/system Python where compatible. Lock native dependencies and validate wheel/platform availability; sandboxing and offline caches are separate concerns.
- **TypeScript**: execute compiled JavaScript under an explicitly selected, pinned runtime (for example Node.js, Bun or Deno), with reproducible dependency installation. Native harness dependencies may narrow that choice independently of the SDK core. TypeScript compilation and type checking occur during install/build, not on every event. Runtime installation/supervision remains a proposal; avoid relying on one platform-specific package manager or implicit proxy configuration.

Runner detects OS/architecture, installs approved pinned runtime/artifacts into a user-owned cache when enabled, checks integrity, and reuses environments keyed by lockfile/toolchain/platform. Show progress and clear failures. Users can choose existing toolchains, disable downloads, configure mirrors and prewarm offline caches. First run, package installation, native extensions, disk space, OS libraries and external services cannot be made invisible or guaranteed; no network means only preinstalled cached dependencies work. Do not download or execute project dependencies merely on registration without consent. Never require server credentials in a build environment.

## Communication and hosting cases

1. **Same Go server process**: explicitly linked node, channel adapter, trusted with full process memory. Fastest plausible path, subject to measurement and configured durability.
2. **Same machine, separate process**: local socket to server; node may have its own environment and OS account. File/socket permissions plus application auth; process may still access anything its OS identity permits.
3. **Different machines**: node initiates authenticated TLS to a reachable server; it can be self-hosted, run as a service, container or managed by a deliberately installed host runner. It uses a server-issued per-instance credential and independent runtime.
4. **Project-local**: an optional layout such as `.agents/nodes/<name>/` contains code, lockfiles, and any declarative metadata. The binding belongs to the server/user configuration outside that repository; do not commit enrollment material. Repo-provided code and dependency scripts are untrusted until reviewed.
5. **Raspberry Pi**: a supported Linux architecture can run the normal SDK/runner if prebuilt binaries, dependencies and resources support it. Start with Linux arm64; test real hardware, network interruption and power loss. 32-bit ARM is a separate support decision.
6. **Arduino/microcontrollers**: not equivalent to Linux, Python/Node or a Go process. Memory, architecture, connectivity, TLS and clocks vary considerably. Future gateway maps a minimal authenticated MQTT or device-specific protocol onto Alloy subjects and policies; devices use firmware-specific clients, not the full SDK. Choose one board and connectivity profile, test secure provisioning and limits before promising support. MQTT QoS is not an end-to-end exactly-once side-effect guarantee.

## Packaging and operations

### Human devices and one-purpose workload identity

A user's primary machine may run an optional Alloy helper linked to a selected remote server. It can provide local-facing MCP, credential-helper, or provider-specific proxy interfaces while the server retains upstream credentials and evaluates grants. The helper is a separately authenticated device, not implicit administrator access; locally available interfaces do not mean every local process can use every server capability. For a native CLI that requires a local token, either broker supported operations or explicitly materialize a short-lived, scoped credential—the latter is visible to that CLI and its OS principal.

Short-lived jobs and one-purpose nodes should use separate workload identities, not a primary-machine identity. Prefer cloud/CI workload identity or OIDC token exchange; use a unique expiring, revocable, narrowly granted key only when federation is unavailable. Neither a helper nor workload federation is implemented by this prototype; exact identity, grant, and credential-exchange APIs remain open. See [the security model](security.md#human-authorized-devices-and-purpose-bound-workloads).

**Future design work:** distinguish server/node source and artifact revisions, SDK/protocol compatibility, capability configuration, credential references, and runtime-state/schema versions. Deployment, upgrade, migration, backup, and rollback must account for these separately; one version number or a Git rollback cannot restore all state or undo external actions. Exact mechanisms remain open and are not prerequisites for the first provider connection.

### Proposed SSH-assisted helper enrollment

**Status: selected product direction, not implemented.** An authorized machine provisions a helper on another machine. SSH goes **to the target being authorized**, not to the original Alloy server to retrieve upstream secrets.

The provisioning machine may be the original server host or a primary user machine running an Alloy instance with explicit permission to delegate the selected capabilities. Access to SSH and authority to grant Alloy access are separate approvals.

```mermaid
sequenceDiagram
    participant A as Authorized provisioning machine
    participant B as Target machine / helper
    participant S as Original Alloy server
    A->>S: Request enrollment within delegation policy
    S-->>A: Approve bounded enrollment
    A->>B: SSH: provision/configure helper and arrange enrollment
    B->>S: Enroll with verified server identity
    S-->>B: Distinct target identity and approved grants
    Note over A: May go offline after setup
    B->>S: Direct authenticated capability requests
```

The diagram expresses logical responsibilities, not a selected credential-exchange protocol or mandatory call ordering. If the server host provisions the target, A and S may be the same machine.

1. Select the original server, SSH target, configured accounts/capabilities, and intended grants. Confirm any installation or changes to an existing target helper.
2. Verify both target SSH identity and the provisioning principal's server-side delegation authority. Do not treat SSH possession as Alloy administration.
3. Through the approved SSH connection, install/start or configure a target helper and arrange protected enrollment. Do not copy the primary machine's identity or upstream credentials to it.
4. Give the target a distinct revocable identity and grants approved by the original server. The target independently verifies that server's identity; SSH alone does not secure its later server connection.
5. **Connect the target directly to the original server by default.** After setup, the provisioning machine is not in the request path and may go offline without removing the target's access, subject to the target's own credential/grant validity and renewal policy.

Routing through the primary machine may be offered as an explicit optional choice later. It would make that machine a runtime dependency and must disclose availability, trust, and credential-handling implications. Do not select it silently when direct connectivity fails. Direct access requires a reachable server and secure remote transport, neither supplied by the current loopback-only SDK; network exposure/tunnels require deliberate configuration.

SSH is a provisioning channel, not the steady-state authorization system or an implicit general remote shell capability for nodes. The helper still manages credentials; it does not make credentials unnecessary. Local processes must not inherit unrestricted helper authority merely by sharing the target machine.

Open details include enrollment exchange, supported OS/install artifacts, SSH implementation, helper discovery/update and supervision, secure credential storage/renewal, partial-failure cleanup, and optional intermediary routing. Reusing existing SSH tools/configuration is a possible implementation, not yet a chosen built-in SSH stack. See [delegation and key issuance](security.md#proposed-interactive-key-issuance-and-delegation).

Terminal selection/approval and setup reporting belong in the [CLI workflow](cli.md#proposed-ssh-assisted-machine-authorization); the diagram above defines the intended runtime relationship rather than duplicating a command specification.

### Other packaging proposals

Ship a single server/CLI executable where feasible, plus language SDK packages; optionally an OCI image and system service templates. Server state lives in a configurable user-owned data directory separate from source/config. Provide explicit backup/restore for server ID, CA, configuration, durable state and vault recovery; test restores on a separate machine while avoiding two active copies with the same identity. Add `doctor`, status, structured logs/metrics and upgrade/migration checks. Do not collect telemetry by default without an explicit privacy decision.

The current [event store](sdk.md#durable-events-between-go-nodes) uses SQLite WAL with full synchronous writes and a process lock, on a local filesystem with one owning server per database. Shared storage and federation are outside that contract. Migrations, retention policies, tested backup/restore, and stronger filesystem/power-loss guarantees remain operational work. Postgres or NATS JetStream can be evaluated later against measured throughput and availability requirements.

### Proposed source, deployments, and runtime state

Version server composition, node code, and any optional manifests or event schemas in user-owned Git repositories. A local instance can run a working checkout; a hosted deployment should identify its approved commit or artifact digest and report what it is actually running. Server and node projects can be versioned together or separately. Publishing a Git revision does not start a deployment.

Keep secrets, the SQLite event database, and logs outside Git, in environment-appropriate storage. Editing or reviewing source, granting runtime access, and deploying an artifact require separate authority. Rolling back a deployment changes the running revision; it does not undo delivered events, database migrations, or external side effects. Hosting provider, build system, sync workflow, and rollback policy remain open. See [CLI editing and deployment ideas](cli.md#proposed-editing-and-deployments).

## Runtime safety and observability

Define per-node quotas: concurrent handlers, queue depth, event/payload size, resource calls, process restarts, timeouts and log volume. Trace events with correlation IDs and status without logging secrets/payloads by default. A project watcher or poller is a long-running node which emits events and supports shutdown; webhooks require signature verification, replay protection and explicit public exposure. A hot reload is a development feature: rebuild/restart with drain and surface failures, not an atomic production deployment claim.
