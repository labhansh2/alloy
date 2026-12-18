# Distributed-systems building blocks for Alloy

**Status:** research; comparison of future candidates, not a selected stack.  
**Reviewed:** 2026-12-07

## Summary

Alloy's distributed-intelligence direction is not served by one networking product. It may eventually need independently replaceable mechanisms for peer connectivity, coordination, durable execution, replicated data, and workload isolation. These mechanisms solve different failure modes and must remain beneath Alloy's user-facing concepts and authorization policy.

The clearest candidates from this survey are:

- **Peer connectivity:** iroh or libp2p when devices need direct connections through NATs. WireGuard with a self-hosted control plane such as Headscale is an alternative when a private IP overlay is acceptable and users can operate a network.
- **Messaging:** retain Alloy's current local durable-event system for now. Evaluate NATS JetStream if measured needs require server-mediated multi-node messaging, persistent streams, or shared work distribution.
- **Durable workflows:** consider Restate or Temporal only if Alloy needs long-running tasks that must resume across process failures; both add a stateful coordination service and operational weight.
- **Replicated data:** Automerge or Yjs can support local-first, concurrent editing of well-defined shared data. Syncthing is a file synchronization application, not a generic SDK or event bus.
- **Execution isolation:** gVisor or Firecracker could protect a future host that runs untrusted or semi-trusted node code. They are Linux-host-oriented infrastructure, not cross-platform sandbox APIs.

**Recommendation:** do not build a stack from all these components. Preserve Alloy-owned identities, grants, protocol semantics, and storage contracts; introduce candidates only to solve demonstrated scenarios. Keep the existing HTTP/local-event path as a simple fallback. An open-source utility should work without requiring a paid hosted plan; hosted services may remain optional conveniences.

## Alloy's problem space

Alloy's aim is a self-owned, distributed intelligent system that can evolve across programs and devices without forcing one harness, runtime, provider, or UI. Reliability therefore includes more than network uptime:

- a device must be reachable and its identity verified;
- messages and work must have explicit loss, replay, ordering, and retry semantics;
- state must have an authority and a conflict/merge policy;
- code must run only where and with the authority the user approved;
- secrets should remain near the capability that consumes them;
- offline devices and process restarts must have honest recovery behavior.

No tool below provides this whole contract. Peer identity is not user approval; encrypted transport is not capability authorization; CRDT convergence is not semantic correctness; queue redelivery is not exactly-once side effects; and a sandbox is not proof that an input is safe.

## Candidate layers and tools

### 1. Peer connectivity and private networks

#### iroh

Iroh provides key-addressed QUIC connections, NAT traversal, and relay fallback. It is a comparatively focused candidate for Alloy's underlying device-to-device path. Its Go binding is currently documented as experimental/community maintained and with a limited Linux platform matrix, so it needs a platform feasibility spike before production consideration. Public relay/discovery services are optional, but production use can imply service dependence or self-hosting work. See the dedicated [iroh research](iroh-distributed-device-communication.md).

#### libp2p

[libp2p](https://libp2p.io/) is a modular P2P protocol stack, rather than a single transport. It offers transports and components for secure connections, peer identity, multiplexing, NAT traversal, relays, and discovery; implementations exist for Go, Rust, and JavaScript among others. The [Go implementation](https://github.com/libp2p/go-libp2p) is MIT licensed. Its broader flexibility and protocol ecosystem could suit heterogeneous, peer-to-peer networks, but also means more choices and operational concepts than Alloy may need for personal devices. Discovery, relay operation, membership policy, app-level authorization, durable delivery, and state semantics still need an Alloy design. Unlike a managed network, self-hosting does not make the operational burden disappear.

**Alloy fit:** compare against iroh only if interoperability, richer discovery, or network topology needs exceed a small paired-device connection model. Avoid making libp2p Peer IDs the only Alloy identity format.

#### WireGuard, Tailscale, and Headscale

[WireGuard](https://www.wireguard.com/) establishes encrypted IP tunnels between configured peers; key distribution and configuration management are deliberately outside its scope. It can be a simple, efficient substrate for users who already operate a VPN, but Alloy would inherit network setup and route management rather than provide seamless application-level peer connections.

[Tailscale](https://tailscale.com/) packages WireGuard connectivity with a control plane, enrollment, NAT traversal, and related services. [Headscale](https://headscale.net/stable/) is a self-hosted implementation of the Tailscale control server for a personal/small tailnet. Headscale is BSD-3-Clause licensed. Tailscale's own repository describes the control server and GUI clients for proprietary OSes as exceptions to its open-source components; using Tailscale's hosted coordination also creates an optional service dependency. Headscale gives more control but requires the user to operate the control server and stay compatible with Tailscale clients.

**Alloy fit:** a user-configured overlay network could be a deployment option or a way to test multi-host scenarios before Alloy has pairing. It should not become an Alloy prerequisite: it puts network enrollment and administration on the user and offers IP reachability, not per-capability grants.

### 2. Messaging and work coordination

#### NATS and JetStream

[NATS](https://docs.nats.io/) is a broker-based messaging system with a small Go server and clients in many languages. Core NATS is online pub/sub and request/reply; JetStream adds persisted streams, replay, acknowledgements, and at-least-once delivery. NATS Server is Apache-2.0 licensed and can be self-hosted. Hosted NATS services and commercial support are optional, but using them trades operating burden for a provider and recurring cost.

JetStream could help if Alloy needs multiple independent hosts to share durable messages, queue work among replicas, or replay a stream. It would not make external effects exactly once: handlers need idempotency and defined retry behavior. It is a broker-based coordination layer, not peer-to-peer device connectivity. A broker deployment also introduces availability, storage, upgrades, credentials, and administration that Alloy's current local SQLite event store avoids.

**Alloy fit:** strongest candidate for a future server-mediated multi-host coordination backend, conditional on evidence that the current single-server event coordination is insufficient. Evaluate whether Alloy can hide the broker behind its own event contract and run without an external NATS service for local-first use.

### 3. Durable workflows and agent execution

#### Temporal

[Temporal](https://docs.temporal.io/temporal) records workflow progress and replays it so long-running application work can resume after process or network failure. The Temporal server is MIT licensed and can be self-hosted; Temporal Cloud is an optional paid hosted service. A production self-hosted installation has a database, service operations, upgrades, visibility, security, and monitoring to manage. Workflow code must obey deterministic replay rules, and activities with external side effects still require idempotency/compensation design.

#### Restate

[Restate](https://docs.restate.dev/) provides durable execution, stateful keyed objects, timers, and reliable communication, with SDKs including Go and TypeScript. It can be self-hosted or run through Restate Cloud/BYOC services; hosted operation may be paid. Self-hosted deployment is a stateful service with persistent storage and, for clusters, object storage and cluster operations. Its product claims around exactly-once behavior refer to the runtime's processing model; they do not make arbitrary provider calls or external effects mathematically exactly once without application-level idempotency.

**Alloy fit:** both are workflow runtimes, not basic transport or durable-event upgrades. They could be valuable for a future durable agent-run/session layer (wait for approval, resume after days, journal tool calls), but risk imposing one workflow model on a system that aims to complement native agent harnesses. Prototype only around a concrete workflow that the current server/node boundary cannot express safely.

### 4. Replicated and local-first data

#### Automerge and Yjs

[Automerge](https://automerge.org/docs/hello/) is a network-agnostic CRDT data structure library with local persistence, change history, and synchronization mechanisms. Its main implementation is Rust with JavaScript/WASM and other bindings. The core repository is MIT licensed. It suits structured documents that multiple devices may edit offline and later merge.

[Yjs](https://docs.yjs.dev/) provides shared CRDT types, supports offline edits, and keeps the network provider separate. The Yjs core is MIT licensed; the project notes a social expectation that commercial users sponsor maintenance. Its ecosystem includes WebSocket and WebRTC providers and optional paid hosted collaboration services. Yjs is strongest in collaborative document/editor workloads and its core is JavaScript-oriented; Rust-compatible `yrs` and other ports exist, but cross-runtime interoperability and maintenance must be assessed for Alloy.

CRDTs help converge concurrent edits, but convergence is not semantic correctness. Some data does not have a sensible automatic merge (permissions, revocation, secret rotation, ordered operations, billing/action records). Applying CRDT updates also does not imply authorization: a peer must be allowed to read and write the specific document, and maliciously authored updates still need validation.

**Alloy fit:** consider for a narrow, user-visible shared artifact such as a profile, preference set, or collaboratively authored knowledge document—not as the default store for event delivery, credentials, or agent execution history. Define ownership, provenance, tombstone/deletion, retention, and conflict policy first.

#### Syncthing

[Syncthing](https://syncthing.net/) is a complete continuous file synchronization application, implemented in Go and MPL-2.0 licensed. It is useful as an existing tool for users to sync folders between their own devices. It is not a generic embeddable event bus, application-level CRDT, or policy-aware Alloy data API. File sync can propagate deletion, stale state, or sensitive files; folder/device configuration and filesystem permissions remain important.

**Alloy fit:** recommend as an optional user-operated file-sync tool for selected export/import workflows or artifacts where ordinary file semantics suffice. Avoid silently syncing Alloy databases, live SQLite WAL files, secret stores, or runtime workspaces. Prefer application-level export and explicit selection over sharing whole directories.

### 5. Workload isolation

#### gVisor

[gVisor](https://gvisor.dev/docs/) provides an application-kernel boundary for Linux containers, reducing the host-kernel interface exposed to a workload. It integrates with OCI/containerd, is Apache-2.0 licensed, and supports Linux hosts. It offers a stronger isolation model than ordinary containers in compatible workloads, with syscall compatibility and performance trade-offs. It does not supply authorization, data minimization, network policy, or safe handling of mounted secrets.

#### Firecracker

[Firecracker](https://firecracker-microvm.github.io/) is an Apache-2.0 licensed VMM for lightweight microVMs. It uses KVM and targets Linux hosts with hardware virtualization (x86_64/Arm64). It can provide a VM boundary for isolated execution but requires a Linux host and substantial runtime/image/network/storage lifecycle work. AWS-hosted Lambda MicroVM offerings are paid services and are separate from using the open-source Firecracker VMM.

**Alloy fit:** these become relevant only if Alloy runs code from untrusted or less-trusted authors on a shared host. They do not fit the current local SDK/server just by virtue of being available. Use platform-specific isolation or delegate execution to a selected host, with least privilege and explicit mounts/network access; never describe containers or a sandbox as a complete security boundary.

## Layering: what can compose

These choices are not mutually exclusive, but an all-at-once stack would be excessive:

```text
Alloy identity, approval, grants, audit, and user-facing concepts
  ├── Alloy communication/event contract
  │     ├── local SQLite delivery (current)
  │     ├── HTTP (current)
  │     ├── optional peer transport: iroh or libp2p
  │     └── optional broker: NATS JetStream
  ├── optional workflow runtime: Temporal or Restate
  ├── optional replicated data model: Automerge or Yjs
  └── optional isolated execution host: gVisor or Firecracker
```

WireGuard/Headscale can sit beneath IP-based transports as a user-operated network. Syncthing sits beside Alloy as a file-sync application, not in the core message path. The architecture needs to keep transport, delivery, data merge, workflow, and sandbox guarantees separate.

## Open-source and paid-service considerations

Most listed core projects are open source, but not all layers have the same service model:

- **Permissive/core licenses observed in primary repositories:** libp2p Go (MIT), Headscale (BSD-3-Clause), NATS Server (Apache-2.0), Automerge (MIT), Temporal server (MIT), gVisor (Apache-2.0), Firecracker (Apache-2.0). Yjs is MIT licensed, with a stated social expectation of sponsorship for commercial use. Syncthing is MPL-2.0, which has file-level copyleft obligations; review exact distribution/use before integrating.
- **Optional hosted/commercial services:** iroh managed relays, hosted NATS offerings, Temporal Cloud, Restate Cloud/BYOC, and managed Yjs providers. The library/server license does not require those services, but plans, feature differences, and service terms need review if chosen.
- **External control/coordination:** hosted Tailscale and hosted P2P relay/discovery infrastructure can be operational dependencies even if the client has open components. Self-hosting alternatives exist for some (e.g. Headscale, NATS, iroh relays), with operator costs and maintenance duties.
- **No blanket license conclusion:** dependencies, language bindings, bundled binaries, and transitive modules may have distinct licenses. Any adoption needs a pinned-version license/SBOM review. A paid cloud convenience does not itself close Alloy; a hidden mandatory hosted dependency would undermine the open utility goal.

To preserve Alloy as an open-source utility, maintain a useful local/self-hosted path, make hosted services optional, keep protocol definitions open, and do not gate essential device pairing or durable state behind an Alloy-controlled subscription. Infrastructure still costs money when users self-host; “no license fee” is not “no operating cost.”

## Prioritization for Alloy

1. **Keep current foundations:** local Go server, HTTP capability path, SQLite-backed durable event delivery, and existing authorization boundaries.
2. **Explore connectivity only when a real two-device workflow requires it:** evaluate iroh and libp2p; use a user-managed WireGuard/Headscale network as a useful control case. Test pairing, revocation, and network failure, not just a successful ping.
3. **Explore brokered coordination only when multiple hosts need shared durable queues:** compare NATS JetStream to extending current event coordination. Define recovery, dedupe/idempotency, storage, and who operates the broker.
4. **Explore durable execution only for long-running agent workflows:** compare Temporal and Restate with a minimal Alloy journal before taking a dependency on either runtime.
5. **Explore replicated data only for an explicit offline-editable artifact:** compare Automerge and Yjs with merge fixtures and authorization policy. Do not begin with credentials or event logs.
6. **Add sandboxing only for a defined untrusted-code threat model:** choose based on host OS and compatibility. Keep it separate from node identity and capability grants.

## Evaluation gates

For each candidate, require:

- a concrete user story and explicit data/control flow;
- a fallback and honest offline/restart behavior;
- target-platform build and runtime tests;
- identity binding, least-privilege authorization, revocation, and abuse limits;
- crash, partition, duplicate, replay, malformed input, and upgrade tests appropriate to the layer;
- resource, latency, bandwidth, disk, CPU, memory, and operator-effort measurements;
- self-hosted/no-paid-account proof where that is a stated open-utility requirement;
- pinned-version dependency and license audit, plus security/maintenance review.

Do not use one layer's guarantees to claim another's: JetStream at-least-once is not exactly-once side effects; CRDT convergence is not trusted content; a P2P encrypted link is not access permission; workflow replay is not idempotent external action; sandboxing is not a substitute for limiting secrets and mounts.

## Sources

Primary project documentation and repositories reviewed on 2026-12-07. Service prices and plan boundaries change; verify before procurement. License notes are initial repository-level observations, not legal advice or a transitive audit.

- [libp2p](https://libp2p.io/) and [go-libp2p](https://github.com/libp2p/go-libp2p) — modular networking stack, transports, Go implementation, license.
- [WireGuard](https://www.wireguard.com/) — tunnel scope, key distribution outside the protocol, platform model.
- [Headscale](https://headscale.net/stable/) and [repository](https://github.com/juanfont/headscale) — self-hosted Tailscale control server and BSD-3-Clause license.
- [NATS concepts](https://docs.nats.io/nats-concepts/what-is-nats), [JetStream](https://docs.nats.io/nats-concepts/jetstream), and [NATS Server](https://github.com/nats-io/nats-server) — broker and persistence semantics, Apache-2.0 license.
- [Temporal overview](https://docs.temporal.io/temporal), [self-hosted guide](https://docs.temporal.io/self-hosted-guide), and [server repository](https://github.com/temporalio/temporal) — durable execution, service operations, MIT license.
- [Restate documentation](https://docs.restate.dev/) and [repository](https://github.com/restatedev/restate) — durable execution, service state, hosting choices and Go SDK.
- [Automerge documentation](https://automerge.org/docs/hello/) and [repository](https://github.com/automerge/automerge) — local-first CRDT model, network-independent sync, MIT license.
- [Yjs documentation](https://docs.yjs.dev/) and [repository](https://github.com/yjs/yjs) — network-agnostic CRDTs, provider ecosystem, MIT and sponsorship note.
- [Syncthing repository](https://github.com/syncthing/syncthing) — continuous file synchronization and MPL-2.0 license.
- [gVisor documentation](https://gvisor.dev/docs/) and [repository](https://github.com/google/gvisor) — application-kernel container isolation, Linux constraints, Apache-2.0 license.
- [Firecracker project](https://firecracker-microvm.github.io/) — open-source microVM, Linux/KVM requirements, Apache-2.0 and separate managed AWS offering.
- [Alloy architecture](../plans/distribution.md#distribution-and-open-decisions), [messaging contract](../architecture.md#communication-and-event-delivery), and [security boundaries](../security.md#network-and-transport) — current implementation and unresolved Alloy requirements.
