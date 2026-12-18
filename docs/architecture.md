# Alloy architecture

An Alloy server gives programs on the same machine a shared place to configure upstream access and exchange durable events. Programs keep their own execution model. A [node](node.md) can resolve a connection, send an event or consume an inbox without opening a long-lived Alloy session.

## System structure

CLI-managed servers read a versioned JSON definition. Embedded applications register capabilities directly in Go. Both use the same server registration and authorization logic.

```mermaid
flowchart TB
    CLI["CLI · server.json"] --> Registry
    Go["Go application"] --> Registry
    subgraph Server["Alloy server"]
        Registry["Resources, profiles and grants"] --> Access["Authorize the operation"]
        Access -->|Resolve| Settings["Native connection settings"]
        Access -->|Exchange| Gateway["Shared HTTP gateway"]
        Access -->|Publish or consume| Events["Event broker"]
        Events <--> DB[("SQLite")]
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

Each exchange checks access again. The [gateway](server.md#server-request-processing) applies the resource's capacity and upload limits, prepares the request and invokes the configured authentication adapter. General HTTP and provider registrations route beneath a fixed base URL. MCP registrations use one exact endpoint and keep their own session rules. One engine handles outbound HTTP and streams the response.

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

The default server listens on loopback. A Go server can explicitly publish [authenticated MCP routes](sdk-reference/server.md#public-mcp-exposure) through an HTTPS tunnel. Other routes remain local. The same-user CLI binding cannot coexist with a public tunnel.

[Distribution and access](plans/distribution.md), [agent execution](plans/programs.md) and [configuration imports](plans/integrations.md) are proposals. The [product vision](vision.md) describes longer-term goals.
