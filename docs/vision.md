# Product vision

> Alloy helps you grow a self-owned personal intelligent system: interconnected nodes supported by a shared capability server, eventually spanning devices.

Alloy gives users and their agents a place to turn evolving needs, preferences, and understanding into lasting capabilities. Those capabilities can take the form of ordinary programs, connected tools, skills, configuration, stored knowledge, or agents—not only conversations and not only automations.

The server is an enabling capability Alloy provides, not the whole product goal. The system's defining value is how independently useful nodes communicate and build on each other's work over time: YAML-defined agent calls, code that uses intelligence, and pure code can all participate, drawing on the central server's shared resources. Internal communication is a core product focus, not incidental integration plumbing. Distributed execution remains a future direction, not a claim about today's local transport.

This is the intended product direction, not a claim that the current prototype implements it. Engineering details remain proposals until validated by prototypes.

## What “grows with you” means

Your intelligent system should not need to be rebuilt for every new task. As you and your agents discover useful patterns, you can add or refine capabilities that remain available for future work.

Learning does not have to live only in text, vectors, or graphs. It can also become executable software: a watcher that notices something important, a connector to a service, a reusable research capability, or a program that applies a preference you have established.

Growth means extending, connecting, and revising the system over time; these behaviors are not automatically enabled by using Alloy. Users decide how much initiative to delegate.

- **Distant proposal:** user-authorized autonomous changes to code, instructions, or configuration; approval and safety mechanisms remain undefined.
- **Very distant proposal:** model training or fine-tuning as an optional capability, not a requirement for personal intelligence to grow.

Automations are one useful expression of this intelligence. They are not the product's defining identity. Likewise, portable tooling is an enabling capability, not the whole purpose of Alloy.

## Start through the interfaces people already use

Alloy should complement existing agents and development tools rather than introduce a new primary interface.

The intended experience is:

1. **Install Alloy**, guided by an installation skill that an existing agent can follow. Installation provides an SDK, a CLI, and an Alloy MCP server; packaging details remain open.
2. **Describe the system you need to your agent**, or write the code yourself. Server-authoring skills help agents use Alloy effectively without making agent-generated code mandatory.
3. **Declare a server through the CLI or edit its JSON.** The selected next direction is one versioned `server.json` for connections, auth profiles, harness composition, and access policy. Go embedding remains available; a language-specific server-declaration SDK is not required. Custom behavior needs explicit implementation bindings, not competing Go/TypeScript/JSON definitions. Declarations reference credentials rather than contain secrets.
4. **Bring up the local server.** Local CLI lifecycle exists. The planned general definition should run with unavailable services clearly marked when login is missing; setup is explicit through the CLI, not surprise browser prompts during use. Supervision and broader remote execution remain proposals.
5. **Add and evolve nodes** as new needs emerge. Reuse the system's approved capabilities rather than recreate integration and deployment plumbing each time.

The Go SDK supports embedding the local server and connected programs today; the CLI already manages local daemons, node projects, inspection, and explicit service login. An experimental TypeScript node SDK consumes the same server. The next [CLI setup proposal](cli.md#proposed-declarative-service-setup) replaces hardcoded service setup with shared declarations. An administrative Alloy MCP interface and node-visible general discovery remain proposals. Skills guide usage; they do not grant authority.

An **Alloy MCP server** is different from an **upstream MCP connection** configured as a capability. One lets an agent interact with Alloy; the other gives authorized participants access to tools provided elsewhere. Whether they share a process or listener is not part of this vision.

The CLI includes a terminal overview; a separate first-party web, mobile, or desktop product UI is not a prerequisite. Users may build their own interfaces or connect existing ones as nodes.

## A server as the system's shared foundation

A [server project](server.md) brings together the tooling, configuration, resources, and access policy for an Alloy instance. Start with one local server as the common coordination point, then let connected programs extend the system across environments.

The server provides a place to declare and make approved access available to:

- Inference providers, including supported local and cloud endpoints.
- Harnesses and native agent SDK connections.
- Integrations, upstream MCP servers, and explicitly approved host tools.
- Instructions, skills, and reusable configuration.
- Storage or memory resources where the user chooses to configure them.
- Client identities and permissions for access to the system.

Register native service connections with server-managed authentication rather than build a universal model router. Provider inference, MCP tools, and harness execution remain distinct capabilities. Harness configurations can compose approved connections, skills, and workspace access while retaining native SDKs and options. Supported browser/account authentication and API keys should both fit; their entitlements and compatibility remain integration-specific.

The current SDK offers opt-in HTTPS tunnels for native MCP only. Remote workspaces, approved server directories, and tunneled directory access remain future registry possibilities. [Common discovery](architecture.md#proposed-authenticated-discovery) can describe capabilities without replacing their native protocols. Later placement/path optimization must preserve authority and explicit execution location.

“Central” means a common place to configure, discover, and authorize capabilities. It does not require every program, credential, or piece of knowledge to live or execute on one machine. The future direction is one logical system with an authoritative control plane and approved capability hosts: inference on a GPU workstation, an agent on another host, or an internal service on an office machine. These remain proposals, not implemented federation, replication, or automatic migration. Authorized users should eventually provision the consuming host's credentials from any approved machine without distributing every secret everywhere.

Pairing independent servers and distributing one logical server across devices are related but distinct proposals. Their relationship and pairing mechanism remain open: SSH provisioning, Tailscale-like networking, or another approach may contribute, but none is selected. Network reachability does not itself grant Alloy access.

Authentication is provider-specific. A technical proxy experiment does not establish that every consumer subscription can be shared or that a provider permits the intended use. Preserve native SDK capabilities through supported integrations rather than replace every harness with a restrictive universal agent API.

## Nodes are ordinary, connectable programs

Keep the [existing node direction](node.md): reusable, connectable units of execution, written in the language and structure appropriate to their job. A node can be:

- A routine that runs once or on a schedule.
- A long-running watcher, worker, or service connector.
- A substantial program using a full native harness SDK.
- An agent or a program that uses no model at all.
- An existing application, a user-built frontend, or a browser extension connected to Alloy.

A node is not necessarily one workflow step. It can have internal state, ordinary functions and dependencies, background work, and its own application lifecycle. Handler registration and lifecycle hooks remain useful SDK conveniences; their exact APIs and execution arrangements are not fixed by the vision.

A node may be a single script or an existing project that only connects for a resource or event exchange. Its own application can own the lifecycle, or the Alloy CLI can manage it as an executable; neither mode requires restructuring the program around Alloy. Today's CLI supports foreground launch/tracking, not automatic background supervision or restart policies.

Nodes can publish structured events and subscribe to relevant events through the server's broker. Not everything must be an event: resource operations can use request/response, and functions inside a node remain normal function calls. A connector node observes or acts on a service; a resource exposes a capability. Not every configured service needs a node wrapper.

Events let independently authored nodes react to discoveries, request work, and contribute results without hardwiring the whole system into one program. Direct capability calls and agent progress/output streams complement that communication; progress is not automatically a durable workflow event. Future communication design must also support multiple instances of the same node definition, including explicit work sharing/sharding. Routing keys, ordering, and instance membership remain to be designed; sharing work and broadcasting a copy to every subscriber are different choices.

The first implemented path is [self-managed Go nodes with durable local delivery](sdk.md#durable-events-between-go-nodes). Existing subscriptions can receive queued work after downtime, while each application remains responsible for starting and stopping itself. Managed activation, remote delivery, and workflow recovery remain separate questions.

## Reading the Teralith example

In the supplied sketch, **Teralith** is an example user's Alloy server—not a built-in agent or a required system layout:

- Notion and editor watchers publish changes into the system.
- A command watcher subscribes to relevant changes and emits recognized commands.
- A “dreamer” node receives activity events, uses approved harness configuration and a chosen workspace, and emits its results back into the system.
- Shared setup keeps each node from having to reinvent harness login, MCP access, service configuration, and resource discovery.

The important idea is a collection of useful, independently understandable capabilities that can grow together. The dreamer's behavior, `DREAM.md`, event names, and storage layout are application choices, not Alloy requirements. The sketch does not decide whether the dreamer may modify the system or where its workspace lives.

## Boundaries that should survive implementation choices

- **User-owned and inspectable:** users should be able to understand and change their system rather than depend on an opaque hosted intelligence. Export, backup, migration, and change-history mechanisms still need design.
- **Explicit authority:** registration or agent-written code does not grant every credential, tool, or file. Separate provider authentication, client identity, resource permissions, and host execution access.
- **Explicit execution location:** server resources execute where configured; node-local tools execute in the node's environment. A remote node does not inherit a laptop's browser, filesystem, or login. A disconnected node cannot use an unavailable server resource.
- **Future shell access:** nodes should eventually be able to request shell execution on an explicitly selected server or node machine under user-approved permissions; pairing alone grants none, and the mechanism is undecided.
- **Complement existing ecosystems:** retain native application and harness APIs. Do not require replacing workflow frameworks, agent interfaces, or ordinary code organization.
- **Agnostic by direction, specific in support:** language, runtime, OS, provider, and harness independence are goals. Each supported combination needs an actual integration and tests; not all combinations work on day one.
- **Efficient and secure by evidence:** low overhead and secure information exchange are goals, not unmeasured fastest-transport or absolute-security claims.

## How to test the direction

Start with a small personal system: an agent helps create a local server, configures one useful capability, and connects a node that does real work. Add a second node that reuses that setup and exchanges meaningful information with the first.

Then change a need or preference and see whether the system can be adapted without rebuilding its foundation. Inspect the resulting behavior, effective permissions, failures, and how the change can be stopped or undone.

The practical test is:

> Does the system become more useful as you and your agents extend it, while keeping setup, authority, and ongoing maintenance understandable?

Use this test to choose implementation work. Do not make a durable workflow engine, cloud deployment platform, polished UI, or universal configuration translator a prerequisite unless a concrete need demonstrates why it is necessary.
