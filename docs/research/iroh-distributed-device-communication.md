# iroh as an underlying transport for distributed Alloy

**Status:** research; candidate technology only, not an Alloy decision or implementation commitment.  
**Reviewed:** 2026-12-07

## Executive assessment

iroh is a credible candidate for the _networking substrate_ beneath Alloy: it gives applications encrypted QUIC connections addressed by stable cryptographic endpoint IDs, attempts direct peer-to-peer connectivity through NATs, and can fall back to relays. Its application protocols are negotiated independently over those connections. That is a good match for Alloy's intent to let selected devices and programs communicate without making a vendor network product or a new public API the center of the system.

The fit is strongest for **pairing/bootstrap, authenticated device-to-device streams, and optional bulk transfer between already-authorized hosts**. It could help Alloy move events, work requests/results, capability invocations, and data between machines. It does **not** supply Alloy's semantics: durable event storage, subscriptions, work sharing, capability grants, device approval/revocation, distributed state consistency, agent execution, or credential provisioning remain Alloy responsibilities.

The licensing does **not** force Alloy to become closed source. The core iroh repository and the FFI repository are dual-licensed MIT/Apache-2.0. Self-hosted relays are available as open-source software; paid Iroh Services are optional hosted infrastructure, not a license fee required to use the libraries. However, the default public relay and DNS/Pkarr services are third-party dependencies with rate limits and no uptime guarantee. Production reliance on n0-hosted services can incur recurring charges or create availability/vendor dependence; Alloy can instead support user-operated infrastructure, subject to operational costs.

**Recommendation:** keep iroh on the shortlist and evaluate it behind an Alloy-owned transport boundary. Do not adopt the current community Go binding as the production path yet: the official Go page labels it experimental, says it is community maintained, and documents Linux x86_64 and aarch64 (musl) only. Before any commitment, prove an approach for Alloy's macOS, Windows, Linux, and relevant mobile targets; validate the licensing of the exact dependency graph; and compare the operational cost and reliability of self-hosted relay/discovery with existing HTTP paths.

## Why this relates to Alloy's goals

Alloy's goals include self-owned, distributed personal intelligence; reducing repeated setup; and remaining language-, runtime-, OS-, provider-, and harness-agnostic. Iroh's key-addressed connectivity and language bindings are relevant because they can make _reachability_ less tied to IP addresses, port forwarding, and a central application server. Devices can establish direct links when possible and use a relay when not.

This is an enabling mechanism, not distributed intelligence itself. The system still needs to decide which nodes are trusted, what information each may access, how work and knowledge are represented, where state is authoritative, how disconnected work converges, and how users inspect or revoke access. A transport connection must never be interpreted as an Alloy grant.

## What iroh provides

- **Endpoint identity and connections.** Applications dial an endpoint ID rather than requiring a stable IP address. Iroh uses QUIC, providing encrypted connections, concurrent streams, and datagrams. The application declares protocol identifiers using ALPN and defines the messages and behavior above the connection.
- **Connectivity across NATs.** Endpoints coordinate through relays and attempt direct UDP hole punching. If a direct route cannot be established, traffic can continue over a relay. The iroh documentation reports direct connectivity in roughly nine out of ten network conditions; this is a vendor-reported generalization, not an Alloy acceptance guarantee.
- **Address lookup.** The default N0 preset uses public DNS/Pkarr services to publish and resolve signed endpoint records. These records are signed by endpoint keys; the default publication contains the home relay URL and does not publish internal IPs. Address lookup is configurable and can be replaced or disabled.
- **Relay software and services.** Relays coordinate connections and forward encrypted traffic when needed. The source and binary are available for self-hosting. Managed shared/dedicated relays and related services are available from n0.
- **Composable protocols.** Iroh supplies connections rather than a fixed application framework. The ecosystem includes blob transfer, gossip, and document-sync protocols, as well as the option to define an Alloy-specific ALPN protocol.
- **Multiple language routes.** Rust is the primary implementation. Official FFI bindings cover several languages; the Go binding is community maintained and explicitly experimental in the current Go documentation.

## Where Alloy could use it

The following are candidate placements, not proposed shipped behavior:

| Alloy concern                      | Possible iroh role                                                                                                                                          | What remains Alloy-owned                                                                                                                                                                                                                      |
| ---------------------------------- | ----------------------------------------------------------------------------------------------------------------------------------------------------------- | --------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------- |
| Pairing selected devices           | Exchange endpoint identity and establish a reachable encrypted channel after a user-approved bootstrap.                                                     | Human approval, verified device labels, pairing ceremony, grant scope, revocation, recovery, and protection against pairing the wrong endpoint. Endpoint IDs prove key possession, not that a key belongs to the user's intended device.      |
| Node/server communication          | Carry an Alloy-defined control protocol between nodes and a coordinator, or between nodes where the topology permits.                                       | Authentication-to-Alloy identity mapping, authorization on every operation, protocol versioning, request limits, audit policy, and fallback behavior.                                                                                         |
| Events and work coordination       | Deliver low-latency event notifications or work messages; possibly carry acknowledgements over streams.                                                     | Existing durable event commit/lease/ack semantics, retry policy, idempotency, history, subscription rules, backpressure, and multi-instance work distribution. A QUIC stream is not a durable queue.                                          |
| Remote capability calls            | Carry a request to a selected host that owns a provider, MCP connection, or other capability.                                                               | Capability discovery, user grants, secret locality, permission enforcement, credential refresh, and sanitized error contracts. The peer link must not expose upstream credentials to the relay or an unapproved peer.                         |
| Distributed intelligence artifacts | Transfer large artifacts, snapshots, or content-addressed chunks directly when both peers are authorized. Evaluate iroh-blobs separately if this is needed. | Which memories/code/model outputs are shared, provenance, retention, conflict resolution, integrity policy, privacy, deletion, and access controls. Content addressing verifies bytes, not whether sharing is permitted or semantically safe. |
| Peer-to-peer coordination          | Explore gossip for ephemeral announcements among a known group of participating nodes.                                                                      | Membership, message authorization, durable replay, ordering, delivery guarantees, and safe scaling. Gossip is not a replacement for the current event store or broker.                                                                        |
| Remote execution                   | Potentially provide a path for session/control streams to an explicitly selected host.                                                                      | Sandbox policy, workspace ownership, runtime/session lifecycle, explicit placement, and workload-scoped credentials. Networking does not itself make remote execution safe.                                                                   |

The most conservative first experiment would be **a device-pairing transport spike**: use iroh only to connect two test endpoints and exchange a small, versioned Alloy handshake. Keep current local HTTP and durable-event behavior unchanged. A later prototype could carry notifications or an opt-in artifact transfer, but should not silently move the event system or credentials onto a new path.

## Fit with current Alloy architecture

Alloy currently has a local Go server and HTTP event/capability paths. Its architecture says HTTP remains the current transport, while distribution topology, pairing, identity binding, and remote provisioning are undecided. Iroh would fit _below_ these product boundaries as an optional transport adapter, not as an end-user API, identity authority, capability catalog, or replacement for the Alloy server.

A useful conceptual layering is:

1. **Alloy identity and policy:** approved device/node identities, grants, revocation, capability visibility, and audit.
2. **Alloy communication protocol:** versioned operations and event/control semantics, independent of the network path.
3. **Transport adapter:** current HTTP path and a possible iroh path, selected by configuration/policy. Iroh endpoint keys must be bound to Alloy-approved identities.
4. **Network facilities:** direct QUIC, optional relays, and configurable address lookup.

This separation supports the language/runtime-agnostic goal only if Alloy owns the protocol contract and has interoperable implementations. Exposing raw iroh endpoint IDs, tickets, ALPNs, or service account keys as the only public enrollment interface would make the technology front-facing and couple Alloy users to it, contrary to the stated intent.

Iroh also should not be presumed to replace an always-available coordinator. A phone or laptop may be asleep or offline; durable history, capability registry, subscriptions, and asynchronous work may still need a reachable Alloy server or storage/forwarding service. Peer-to-peer reachability and durable distributed coordination solve different problems.

## Open-source and commercial considerations

### License of the code

The primary [iroh repository](https://github.com/n0-computer/iroh) identifies MIT and Apache-2.0 licenses. The [iroh-ffi repository](https://github.com/n0-computer/iroh-ffi) does likewise. Both are permissive licenses commonly compatible with open-source utilities and commercial distribution, subject to their notices and license terms. The community [Go binding](https://git.coopcloud.tech/decentral1se/iroh-go) should be reviewed separately at the exact revision Alloy might use, including its Rust/FFI dependencies and bundled artifacts. This research is not legal advice or a full transitive-license audit.

There is no indication in these licenses that use of the libraries requires Alloy to become closed source or pay a royalty. A paid service offering by the project authors is separate from the open-source license of the client/server code.

### Hosted services and costs

- The N0 public relays and DNS/Pkarr servers are documented as free to use, but public relays are rate-limited and carry no SLA; current relay guidance describes them as development/hobby infrastructure. DNS/Pkarr public services are also rate-limited and have no guaranteed uptime.
- As documented at review time, **Shared Relays cost $19/month** for four global relays, up to 10,000 concurrent connections and 100 GB monthly relay egress, with published overage rates. The Pro plan has a 30-day trial. Prices/limits are mutable; check the current pricing page before any procurement decision.
- Dedicated/enterprise managed infrastructure and professional support are paid options. These may be convenient, but choosing them would make Alloy deployments depend on a commercial provider and API credentials.
- The self-hosted relay implementation is open source. Self-hosting avoids n0 service charges and permits control over relay URL, placement, and metadata, but creates infrastructure, bandwidth, TLS, monitoring, patching, and on-call costs. Self-hosting the relay alone does not necessarily replace public address lookup; Alloy would need to configure its own DNS/Pkarr lookup or another supported directory/bootstrap path if it wants to avoid n0-hosted lookup too.
- Relayed traffic egress is what managed relay billing measures; direct peer-to-peer traffic does not pass through and is not billed as relay egress. With self-hosted relays, the operator's own provider bills the network/compute.

**Open utility implication:** Alloy can remain fully open source and usable without a paid iroh subscription if it supports current HTTP operation and self-hosted/configurable iroh infrastructure. If default behavior silently requires an n0 account, paid relay plan, or proprietary hosted discovery to function reliably, the source may remain open but the practical utility would be service-dependent. Avoid making that a hard requirement.

## Security, privacy, and operational caveats

- Iroh documents end-to-end encryption between endpoints, including when traffic is relayed. A relay cannot read application payloads, but it can observe connection metadata, including endpoint identities, IP addresses, timing, and the volume it carries.
- Direct connections expose peers' public IP addresses to each other. A relay does not hide this; the docs describe relay-only mode as upcoming, and one relay hop is not anonymity. This matters for user-selected devices on untrusted networks.
- The default public relay admits endpoints broadly and is rate-limited. It is not an Alloy access-control boundary. Application-level authentication and authorization are mandatory regardless of relay choice.
- Public DNS/Pkarr records are signed address records, not private Alloy membership records. Possession of an endpoint ID or a connection ticket is not human approval, a grant, or a secret-management system.
- Relay service authentication has its own project-wide API key model. If Alloy ever uses managed relays, those service credentials are additional sensitive configuration and must not be confused with per-device Alloy credentials.
- Peer-to-peer connectivity can be blocked by some corporate or cellular networks; relay capacity and connection fallback must be tested in target environments. Endpoint lifetimes, sleep/wake, path changes, process restarts, mobile background restrictions, and protocol-version mismatch need explicit handling.
- Iroh's connection reliability does not equal durable application delivery. Alloy must preserve its event guarantees, bounded payloads, duplicate handling, cancellation, and recovery semantics above the transport.
- A transport migration increases attack surface and makes dependency lifecycle, CVE response, cross-compilation, reproducible builds, SBOM/license review, and wire-protocol compatibility part of Alloy operations.

## Main adoption risks and decision gates

1. **Go support is not ready for a broad Alloy commitment.** The documented target matrix is Linux-only and the bindings are experimental/community maintained. Investigate Rust FFI as an alternative, but first measure packaging, cgo/FFI lifecycle and build complexity across Alloy targets. Also compare implementing the transport adapter in Rust versus waiting for supported Go bindings.
2. **Service dependence needs a deliberate policy.** Choose whether default development mode may use N0 public relays/DNS, whether production must self-host, and how users can configure a different directory/relay. Document that public infrastructure has no SLA.
3. **The app protocol is not supplied.** Define only the minimal Alloy protocol needed by a prototype; version it and retain transport independence. Don't adopt iroh-gossip, iroh-docs, or blobs until a concrete requirement justifies their distinct semantics.
4. **Identity and approval are Alloy's hard problem.** Design a user-visible pairing ceremony and identity binding before exposing cross-device requests. Enforce least privilege and revocation in Alloy even if a relay is authenticated.
5. **Keep current guarantees.** Demonstrate offline recovery and durable event behavior independently of whether the peer link is direct or relayed. Ensure a failed iroh connection can fall back to the existing HTTP path where policy permits.
6. **Validate platforms and licensing.** Build/run the actual dependency graph on macOS, Linux, Windows, and any mobile targets in scope; verify architecture/libc support, distribution constraints, and every transitive license at a pinned version.
7. **Benchmark the right workloads.** Measure connection establishment, direct-vs-relayed success, CPU/memory, throughput, battery impact, latency, bandwidth cost, reconnect behavior, and number of peers. Compare against current HTTP and at least one alternative path (e.g., a user-operated VPN/overlay or a conventional rendezvous + TLS transport).

## Alternatives and comparison frame

Iroh is most compelling when Alloy needs direct device-to-device reachability with automatic NAT traversal and QUIC streams, and wants an open-source/self-host option. It may be unnecessary for devices that can already reach a trusted Alloy server through ordinary HTTPS; current HTTP remains simpler and supported today. A VPN/overlay network delegates membership and reachability to that network and may be preferable in managed environments, but does not define Alloy's application protocol or grants. WebRTC data channels provide another NAT-traversal option but bring different browser/session and signaling integration requirements. A conventional relay-only HTTPS/WebSocket design may be operationally simpler but routes all bytes through infrastructure.

This is a framing, not a completed benchmark or exhaustive product comparison. The decision should follow Alloy's device/platform matrix, privacy needs, expected relay use, and deployment model rather than feature count alone.

## Suggested evaluation plan

1. Pin the current iroh and Go-binding revisions and inspect their actual licenses, release cadence, security policy, API stability, dependencies, and supported build targets.
2. Build a two-device proof of concept on Alloy's supported desktop OSes. Establish identity, exchange a protocol version and a non-sensitive health message, and test explicit rejection of unknown peers.
3. Test same LAN, home NAT, symmetric/strict NAT, enterprise firewall, cellular, offline peer, sleep/wake, and relay-only failure cases. Record direct vs relayed paths without assuming the published 90% figure.
4. Configure a self-hosted relay and address lookup. Demonstrate a clean installation with no paid account, and compare it with the free public N0 defaults and a paid managed relay as an optional deployment.
5. Exercise Alloy's policy boundary: revoked device, expired authorization, unauthorized capability, replayed message, malformed/oversized message, and peer identity mismatch. Confirm relay presence never grants access.
6. Prototype one narrow workload, preferably pairing plus a short-lived control stream. Only test event transport or content sync after defining required semantics and comparing to current durable HTTP behavior.
7. Make an explicit ADR decision (adopt, defer, or reject) with platform, security, cost, and maintenance evidence. No adoption follows from this research document alone.

## Sources

Primary sources reviewed on 2026-12-07; service plans and compatibility details can change:

- [iroh Go language documentation](https://docs.iroh.computer/languages/go) — experimental/community-maintained Go bindings and documented Linux architectures.
- [iroh compatibility matrix](https://docs.iroh.computer/compatibility) — upstream core OS/hardware/transport claims; these are not proof that the Go binding supports each target.
- [iroh repository](https://github.com/n0-computer/iroh) — core code, dual MIT/Apache-2.0 licensing, QUIC/NAT traversal, relay source.
- [iroh-ffi repository](https://github.com/n0-computer/iroh-ffi) — language-binding scope, community Go binding listing, dual MIT/Apache-2.0 licensing.
- [Relays concept](https://docs.iroh.computer/concepts/relays) — relay behavior, free public relay caveats, managed/self-host choices.
- [NAT traversal concept](https://docs.iroh.computer/concepts/nat-traversal) — connection establishment and fallback.
- [Security and privacy](https://docs.iroh.computer/concepts/security-privacy) — encryption, metadata exposure, IP disclosure, controls.
- [DNS/Pkarr address lookup](https://docs.iroh.computer/connecting/dns-address-lookup) — signed address records, hosted and self-hosted lookup.
- [Protocol concepts](https://docs.iroh.computer/concepts/protocols) — ALPN and application protocol boundaries.
- [Public relays](https://docs.iroh.computer/iroh-services/relays/public) and [self-hosting](https://docs.iroh.computer/iroh-services/relays/self-hosted) — usage limits and operator path.
- [Shared relay plan](https://docs.iroh.computer/iroh-services/relays/shared) and [billing overview](https://docs.iroh.computer/iroh-services/billing) — price, included usage, and metering at review time.
- [Alloy architecture](../plans/distribution.md#distribution-and-open-decisions), [pairing direction](../plans/distribution.md#pairing-direction), and [security requirements](../plans/distribution.md#human-authorized-devices-and-purpose-bound-workloads) — current Alloy direction and unresolved boundaries.
