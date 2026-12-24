# Alloy architecture

An Alloy server gives programs on the same machine a shared place to configure upstream access and exchange durable events. Programs keep their own execution model. A [node](node.md) can resolve a connection, send an event or consume an inbox without opening a long-lived Alloy session.

## System structure

Embedded applications register capabilities directly in Go, Alloy's primary interface. The experimental CLI compiles supported declarations from `server.json` into the same core registration and authorization logic.

```mermaid
flowchart TB
    CLI["Experimental CLI · server.json"] --> Registry
    Go["Go application"] --> Registry
    subgraph Server["Alloy server"]
        Registry["Resources, profiles and grants"] --> Access["Authorize the operation"]
        Access -->|Resolve| Settings["Native connection settings"]
        Access -->|Exchange| Gateway["Shared HTTP gateway"]
        Access -->|Publish or consume| Events["Event broker"]
        Events <--> DB[("SQLite")]
        Gateway -->|stdio session| Child["Server-owned MCP process"]
        Gateway --> Auth["Upstream authentication"]
        Auth <--> Source["Managed record or explicit source"]
    end
    Node["Node or native client"] --> Access
    Settings -->|Alloy endpoint and client authority| Node
    Auth -->|Fixed target| Upstream["HTTP API, inference provider or MCP server"]
```

### Resolve a connection

The server checks the client's grant for the named resource. A harness profile also requires access to every referenced dependency. The node receives Alloy settings and supplies them to a native client. Resolution neither contacts the upstream nor starts a harness. Credentials in resolved settings retain the client's existing Alloy grants.

### Make a native request

Each exchange checks access again. The [gateway](server.md#server-request-processing) applies the resource's capacity and upload limits, prepares the request and invokes the configured authentication adapter. General HTTP and provider registrations route beneath a fixed base URL. MCP registrations expose one exact endpoint. For stdio, the MCP gateway starts a server-side child per authorized session and relays JSON-RPC over pipes. One engine handles outbound HTTP and streams the response.

### Coordinate work

Events follow a separate path. The broker commits a publication and matching deliveries to SQLite. Programs run their own handlers and acknowledge deliveries through the SDK. A provider stream or an MCP response does not create an event.

## Architectural boundaries

- **Configuration and state.** Portable definitions contain declarations and references. Private runtime bindings, credential records and event databases have separate lifecycles. A configuration rollback cannot undo an external side effect.
- **Grants and credentials.** The server authorizes Alloy clients. Upstream authentication proves the server's authority to a service. Sharing a credential profile leaves grants and exchange capacity independent. See [security boundaries](security.md).
- **Policy and mechanics.** Provider presets supply endpoint defaults and required restrictions. MCP owns discovery, audience checks and mapping sessions to clients. Common request preparation, credential application, destination checks and forwarding live in the HTTP layer. See [package ownership](server.md#internal-implementation-boundaries).
- **Configuration and execution.** A [harness profile](sdk-reference/harness.md) bundles native options and connections. The caller owns the process, files, workspace and cleanup. The CLI can [launch local projects](../cmd/alloy/README.md#foreground-node-execution) in the foreground.

## Communication and event delivery

Use a direct call for a result from a specific service. Use a subject when producers and consumers should run independently. Create a subscription before publishing any work it must retain through downtime. New subscriptions start with future publications; distinct subscriptions each receive a copy.

Delivery is at least once. Handle duplicates and keep side effects idempotent: publishing a follow-up and acknowledging an input are separate operations. See [leases and retries](sdk-reference/node.md#durable-events) and [event storage](server.md#event-coordination-and-storage).

## Deployment boundary

The default server listens on loopback. An embedded application's `Run` owns the lifetime of its opt-in same-user binding. The binding is local resource authority; only a CLI-managed daemon has the separate CLI control listener. For remote access, the operator routes HTTPS and WebSocket upgrades to the same HTTP listener. [Same-user access](sdk-reference/server.md#same-user-access) requires loopback. See [network boundaries](security.md#network-and-transport).

## Proposed communication and discovery

The [product vision](vision.md) includes programs that can find each other and cooperate across machines. The current server handles local delivery. The following questions concern what would have to change as the number of programs and hosts grows.

### Work distribution

Suppose two programs need every research result, but three copies of a worker should split the incoming questions. Separate subscriptions solve the first problem today: each gets a copy. Creating three subscriptions for the workers would process every question three times. Sharing one inbox limits the workers to one active lease at a time.

A future design could assign work by a key such as project ID. It would need rules for joining and leaving a group, reassigning work after failures and preserving any promised ordering.

### Proposed event schemas and streams

- **Schemas:** discoverable versioned payload contracts and shared/generated types; today applications validate their own payload shapes.
- **Observer streams:** progress/output with explicit retention, separate from worker delivery; current event history has no automatic pruning.
- **Ephemeral delivery:** optional disposable messages with explicit loss and backpressure semantics.
- **Event sources:** schedules, tickers, and webhooks may produce ordinary events later.

### Proposed authenticated discovery

Nodes and agent integrations should be able to discover permitted capabilities and event contracts rather than depend entirely on names supplied out of band. A shared discovery model could support CLI/SDK consumers and an Alloy-facing administrative MCP interface, distinct from upstream MCP connections.

Keep the interaction simple: list visible capabilities/subjects, then inspect their descriptions, connection kinds, and registered payload contracts. Discovery reports what a caller may see; operations still enforce access separately. Definitions, instances, and durable subscriptions are different records—a subscription alone is not evidence that a program is running. Protocol shape and bootstrap remain open. See [discovery visibility](security.md#proposed-discovery-authorization).

## Distribution and open decisions

Start with the working local server and HTTP event/capability paths. Eventually, one logical server may coordinate capabilities and communicating nodes across selected hosts. Pairing independent servers is a separate question from distributing one logical server; neither topology nor enrollment mechanism is selected.

- **Remote execution:** adapt native harness server/client boundaries where available; provide a suitable runtime/session boundary for others. Target a local-feeling experience without assuming untested native-client compatibility.
- **Host placement and provisioning:** keep execution location explicit and allow authorized setup to target the consuming host. Routing, disconnection/recovery, and credential handoff need design.
- **Node identity and binding:** how self-managed programs select/authenticate to a server, and how YAML relates to connection settings, remain [node design questions](node.md#connection-and-identity-questions).
- **Transports:** retain HTTP today. gRPC, broader WebSocket/SSE use, NATS/MQTT, iroh-style peer connectivity, and local/path optimizations are deferred options, not commitments. Any peer transport would be an internal path beneath Alloy-owned protocols, not a front-facing API or source of grants. New transports must preserve communication semantics and authority. See [iroh transport research](research/iroh-distributed-device-communication.md).
- **Future distributed-system building blocks:** peer networking, brokered coordination, durable workflows, replicated data, and isolated execution solve separate problems; none is selected. Add them only for a demonstrated scenario, behind Alloy-owned identity, grants, and semantics, with a useful self-hosted path. See [candidate comparison](research/distributed-systems-building-blocks.md).

These are open architectural questions, not an implementation sequence. See [agent execution](server.md#callable-agent-execution), [node lifecycles](node.md#lifecycle-and-execution-ownership) and the [product vision](vision.md).

### Pairing direction

Pairing is the proposed direction for connecting the system across machines; a dedicated machine helper is not required. Existing key-based client access remains separate, and its future relationship to pairing is open. Pairing independent servers and distributing one logical system across hosts are distinct questions, not an automatic merger of identities or state. Participants, identity/approval, networking, topology, recovery, and withdrawal remain undecided; pairing alone does not replicate credentials or grant host execution authority. See [delegation boundaries](security.md#proposed-interactive-key-issuance-and-delegation).
