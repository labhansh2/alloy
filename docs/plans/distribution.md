# Distribution, messaging and access

**Proposal.** [Local event delivery](../server.md#event-coordination-and-storage) and [native connections](../security.md#native-connection-boundaries) provide the starting point. No distributed topology, pairing protocol or discovery API has been selected.

## Work distribution

**Multi-instance communication needs explicit work distribution.** Independent subscriptions receive separate copies; instances sharing work need a distinct work-sharing/sharding design. Shard keys, instance membership, assignment/rebalancing, ordering, and recovery remain open. Today's leases are not an ordered-partition or keyed-sharding implementation.

### Proposed event schemas and streams

- **Schemas:** discoverable versioned payload contracts and shared/generated types; today applications validate their own payload shapes.
- **Observer streams:** progress/output with explicit retention, separate from worker delivery; current event history has no automatic pruning.
- **Ephemeral delivery:** optional disposable messages with explicit loss and backpressure semantics.
- **Event sources:** schedules, tickers, and webhooks may produce ordinary events later.

## Proposed authenticated discovery

Nodes and agent integrations should be able to discover permitted capabilities and event contracts rather than depend entirely on names supplied out of band. A shared discovery model could support CLI/SDK consumers and an Alloy-facing administrative MCP interface, distinct from upstream MCP connections.

Keep the interaction simple: list visible capabilities/subjects, then inspect their descriptions, connection kinds, and registered payload contracts. Discovery reports what a caller may see; operations still enforce access separately. Definitions, instances, and durable subscriptions are different records—a subscription alone is not evidence that a program is running. Protocol shape and bootstrap remain open. See [discovery visibility](#proposed-discovery-authorization).

## Distribution and open decisions

Start with the working local server and HTTP event/capability paths. Eventually, one logical server may coordinate capabilities and communicating nodes across selected hosts. Pairing independent servers is a separate question from distributing one logical server; neither topology nor enrollment mechanism is selected.

- **Remote execution:** adapt native harness server/client boundaries where available; provide a suitable runtime/session boundary for others. Target a local-feeling experience without assuming untested native-client compatibility.
- **Host placement and provisioning:** keep execution location explicit and allow authorized setup to target the consuming host. Routing, disconnection/recovery, and credential handoff need design.
- **Node identity and binding:** how self-managed programs select/authenticate to a server, and how YAML relates to connection settings, remain [node design questions](programs.md#connection-and-identity-questions).
- **Transports:** retain HTTP today. gRPC, broader WebSocket/SSE use, NATS/MQTT, iroh-style peer connectivity, and local/path optimizations are deferred options, not commitments. Any peer transport would be an internal path beneath Alloy-owned protocols, not a front-facing API or source of grants. New transports must preserve communication semantics and authority. See [iroh transport research](../research/iroh-distributed-device-communication.md).
- **Future distributed-system building blocks:** peer networking, brokered coordination, durable workflows, replicated data, and isolated execution solve separate problems; none is selected. Add them only for a demonstrated scenario, behind Alloy-owned identity, grants, and semantics, with a useful self-hosted path. See [candidate comparison](../research/distributed-systems-building-blocks.md).

These are open architectural questions, not an implementation sequence. See [agent execution](programs.md#callable-agent-execution), [node lifecycles](../node.md#lifecycle-and-execution-ownership) and the [product vision](../vision.md).

### Pairing direction

Pairing is the proposed direction for connecting the system across machines; a dedicated machine helper is not required. Existing key-based client access remains separate, and its future relationship to pairing is open. Pairing independent servers and distributing one logical system across hosts are distinct questions, not an automatic merger of identities or state. Participants, identity/approval, networking, topology, recovery, and withdrawal remain undecided; pairing alone does not replicate credentials or grant host execution authority. See [delegation boundaries](#proposed-interactive-key-issuance-and-delegation).

## Proposed service authentication and remote provisioning

[Current setup](../server.md#common-service-and-setup-lifecycle) is controlled locally. Extending it to remote hosts requires separate authority to administer a target.

- **Provision the consuming host:** authorized setup may eventually originate on another approved machine, but must verify the target and provisioning authority over protected transport. Keep credentials where needed rather than replicate them everywhere. Remote OAuth callback handling and any end-to-end secret-delivery protocol remain open.
- **Agent invocation is separate from dependencies:** calling a remote agent does not hand the caller its credentials, workspace, or shell authority. Runtime dependencies and execution location remain explicit. Future server/node shell access requires separately approved authority; pairing alone grants none.

See [agent execution](programs.md#callable-agent-execution) for the runtime boundary.

### Human-authorized devices and purpose-bound workloads

Future paired participants and one-purpose jobs should use their own approved identities rather than copies of a broad primary-machine credential. A user may approve broad device access without making that device an administrator of every host or server. Workloads should receive only the authority their task needs; workload federation and short-lived credential exchange remain options, not shipped support. Pairing does not require a dedicated helper process.

When native compatibility requires a usable local credential, say so explicitly. Brokering an operation can keep an upstream secret remote; delivering a credential exposes it to the receiving process/user. An integration cannot promise both direct native authentication and zero credential transfer.

### Proposed interactive key issuance and delegation

`AddClient` registers supplied tokens; it does not issue identities. Future [interactive issuance](integrations.md#proposed-interactive-key-issuance) should enforce delegation authority, approved scope/lifetime, independent revocation, and protected secret handoff. Permission to use a capability is not permission to grant it to another principal.

Pairing and enrollment mechanisms remain undecided: SSH access or Tailscale-like reachability is not Alloy authorization. Independent servers do not become one administrative boundary by pairing. Certificate/CA choices, credential exchange, renewal, delegated-grant lifecycle, and disconnected-host revocation behavior need design; no immediate revocation or automatic cascading revocation is promised.

### Proposed discovery authorization

[Discovery](#proposed-authenticated-discovery) should reveal only the caller's permitted metadata, never credentials or payload history. Permission to publish on a subject should not reveal other subscribers or their backlog. Discovery cannot grant invocation, repository, deployment, or administrative access; actual operations still check their own permissions.
