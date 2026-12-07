# Product and architecture

Alloy helps users grow a personal intelligent system through **communicating nodes supported by a shared capability server**. Nodes contribute behavior; the server makes capabilities reusable and coordinates communication. The intelligence can grow as ordinary code, programs using models/harnesses, and future YAML agent calls build on one another's work.

Today, a local Go server supports provider/MCP connections, harness profile composition, and durable events for Go and experimental TypeScript nodes. The CLI manages local servers and node projects. Implementation details belong in [SDK](sdk.md), [Servers](server.md), [Nodes](node.md), and [CLI](cli.md). This document describes the architectural direction; proposed boundaries in the diagram are not additional shipped features.

## System structure

The diagram separates **configuration**, **communication**, and **capability use**. Boxes represent responsibilities, not required packages, processes, or network services. JSON definitions compile into the implemented local HTTP/provider/MCP, event, and harness-profile paths. The dashed remote-runtime path remains a proposal.

```mermaid
flowchart TB
    subgraph Authoring[Configuration and setup - JSON-first direction]
        CLI[Alloy CLI]
        Definition[server.json - declarations and references]
        Validation[Shared validation and composition]
        CLI -->|Edit| Definition
        Definition --> Validation
        CLI -->|Explicit login / setup| Auth
    end

    subgraph Programs[Participating programs - application-owned or CLI-launched]
        App[Node instance / existing application]
        Worker[Other nodes / worker instances]
        Interface[Local interface or headless caller]
    end

    subgraph Server[Alloy server - shared capabilities and coordination]
        Registry[Configured capabilities, profiles and grants]
        Access[Authenticated access checks]
        Discovery[Capability / event discovery - proposed]

        subgraph Messaging[Event coordination]
            Broker[Subject matching and delivery coordination]
            EventStore[(Event history, subscriptions and delivery state)]
            Broker <-->|Commit / lease / acknowledge| EventStore
        end

        subgraph Connections[Capability connections]
            Resolve[Resolve native connection settings / profiles]
            Adapters[Protocol-specific HTTP / provider / MCP adapters]
            Auth[Shared authentication lifecycle]
            Secrets[(Protected credential storage / explicit sources)]
            Auth <-->|Read / persist managed credentials| Secrets
            Adapters -->|Acquire or renew authority| Auth
        end

        Validation --> Registry
        Registry --> Access
        Access --> Broker
        Access --> Resolve
        Access --> Adapters
        Access -.-> Discovery
    end

    App -->|Publish / receive / acknowledge events| Access
    Worker -->|Publish / receive / acknowledge events| Access
    App -->|Resolve settings and make native requests| Access
    Resolve -->|Connection settings - not upstream secrets| App
    Adapters -->|Apply upstream authentication| Upstream[HTTP APIs / inference providers / upstream MCP]

    subgraph Remote[Future agent execution on a selected host]
        Sessions[Runtime / session adapter]
        Harness[Harness runtime and workspace]
        Sessions -->|Run / stream / cancel| Harness
    end

    Interface -.->|Session interaction / headless invocation| Sessions
    Sessions -.->|Approved profile and dependencies| Access
    Harness -.->|Native capability requests| Access
```

Events pass through the broker; capability operations do not. A provider call uses the provider protocol, an MCP client uses MCP, and a harness retains its own agent loop. Shared configuration and authentication should reduce repeated setup without replacing those native interfaces.

## Architectural boundaries

- **Node versus server:** a node is any participating program, not a mandatory handler class or server-owned process. It may own its lifecycle or let the CLI launch it. A node definition and its running instances are distinct; naming and multi-instance identity need further design.
- **Definition versus state:** one `server.json` defines each CLI-managed server. CLI/manual edits share validation; secrets, runtime bindings, and observed state live separately. Go embedding remains a separate application-owned mode, not another definition silently merged into JSON.
- **Shared authentication versus protocol adapters:** providers, HTTP services, and HTTP MCP should reuse credential acquisition, sources, renewal, and persistence while retaining protocol-specific application and policy. CLI setup is explicit; Alloy manages supported renewal. A valid server can run with some services unavailable pending login. See [service/auth design](server.md#common-service-and-setup-lifecycle).
- **Profile versus execution:** a harness profile composes connections and native options; resolving one does not execute an agent. Callable agents need a runtime/session boundary usable by both interfaces and headless nodes. See [agent execution](server.md#callable-agent-execution).
- **Configuration versus authority:** declaring a resource or attaching a node does not grant access. Shared auth profiles do not merge resource permissions, and reading configuration does not execute extensions. Custom auth/secret backends remain optional escape hatches; prefer MCP for custom tools.
- **Execution location:** gateway access does not move a program, workspace, or local files to the server. Credentials belong where consumed, without blanket replication. A local reference is local to its owning host.

## Proposed messaging contract

Communication is a core product concern, not incidental server plumbing. Nodes should be able to publish discoveries, request work, and contribute results without hardwiring the whole system into one program.

- **Direct capability calls** obtain results through the capability's supported interface.
- **Events** announce facts or coordinate asynchronous work through named subjects and subscriptions.
- **Progress/output streams** observe runs; they are not automatically durable workflow events or worker acknowledgments.

Today, event publishing commits the event and matching subscription deliveries to local durable storage. Existing subscriptions can wait through consumer downtime; new subscriptions do not backfill earlier events. Delivery is at least once, so handlers must tolerate duplicates. Follow-up publication and input acknowledgment are separate operations. Detailed retry/lease behavior belongs in the [API reference](sdk-reference/node.md#durable-events), with [storage mechanics](server.md#event-coordination-and-storage) in the server guide.

**Multi-instance communication needs explicit work distribution.** Independent subscriptions receive separate copies; instances sharing work need a distinct work-sharing/sharding design. Shard keys, instance membership, assignment/rebalancing, ordering, and recovery remain open. Today's leases are not an ordered-partition or keyed-sharding implementation.

### Proposed event schemas and streams

- **Schemas:** discoverable versioned payload contracts and shared/generated types; today applications validate their own payload shapes.
- **Observer streams:** progress/output with explicit retention, separate from worker delivery; current event history has no automatic pruning.
- **Ephemeral delivery:** optional disposable messages with explicit loss and backpressure semantics.
- **Event sources:** schedules, tickers, and webhooks may produce ordinary events later.

## Proposed authenticated discovery

Nodes and agent integrations should be able to discover permitted capabilities and event contracts rather than depend entirely on names supplied out of band. A shared discovery model could support CLI/SDK consumers and an Alloy-facing administrative MCP interface, distinct from upstream MCP connections.

Keep the interaction simple: list visible capabilities/subjects, then inspect their descriptions, connection kinds, and registered payload contracts. Discovery reports what a caller may see; operations still enforce access separately. Definitions, instances, and durable subscriptions are different records—a subscription alone is not evidence that a program is running. Protocol shape and bootstrap remain open. See [discovery visibility](security.md#proposed-discovery-authorization).

## Distribution and open decisions

Start with the working local server and HTTP event/capability paths. Eventually, one logical server may coordinate capabilities and communicating nodes across selected hosts. Pairing independent servers is a separate question from distributing one logical server; neither topology nor enrollment mechanism is selected.

- **Remote execution:** adapt native harness server/client boundaries where available; provide a suitable runtime/session boundary for others. Target a local-feeling experience without assuming untested native-client compatibility.
- **Host placement and provisioning:** keep execution location explicit and allow authorized setup to target the consuming host. Routing, disconnection/recovery, and credential handoff need design.
- **Node identity and binding:** how self-managed programs select/authenticate to a server, and how YAML relates to connection settings, remain [node design questions](node.md#connection-and-identity-questions).
- **Transports:** retain HTTP today. gRPC, broader WebSocket/SSE use, NATS/MQTT, iroh-style peer connectivity, and local/path optimizations are deferred options, not commitments. Any peer transport would be an internal path beneath Alloy-owned protocols, not a front-facing API or source of grants. New transports must preserve communication semantics and authority. See [iroh transport research](research/iroh-distributed-device-communication.md).
- **Future distributed-system building blocks:** peer networking, brokered coordination, durable workflows, replicated data, and isolated execution solve separate problems; none is selected. Add them only for a demonstrated scenario, behind Alloy-owned identity, grants, and semantics, with a useful self-hosted path. See [candidate comparison](research/distributed-systems-building-blocks.md).

These are open architectural questions, not an implementation sequence. Agent execution belongs in [Servers](server.md#callable-agent-execution), program lifecycle in [Nodes](node.md#lifecycle-and-execution-ownership), and broader purpose in [Vision](vision.md).

### Pairing direction

Pairing is the forward direction for connecting the system across machines; a dedicated machine helper is not required. Existing key-based client access remains separate, and its future relationship to pairing is open. Pairing independent servers and distributing one logical system across hosts are distinct questions, not an automatic merger of identities or state.

The participants, discovery/connection mechanism, identity verification, capability approval, disconnection/recovery, and access withdrawal still need design. No SSH provisioning recipe, direct/intermediary routing topology, or networking protocol is selected. Pairing alone does not replicate credentials or grant host execution authority. See [delegation boundaries](security.md#proposed-interactive-key-issuance-and-delegation).
