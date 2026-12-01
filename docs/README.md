# Alloy documentation

Start with [vision](vision.md) for the purpose of Alloy, [architecture](architecture.md) for the broad design, or [SDK](sdk.md) for what is implemented today. Proposed behavior is explicitly labeled; a command or diagram in a proposal is not an available product feature. Private planning documents are excluded from this index.

## Core documents

Each topic has a primary home; related documents link there rather than repeat its detailed contract:

1. [Vision](vision.md): product goals, intended experience, and non-goals.
2. [Architecture](architecture.md): current-state overview, system boundaries, and proposed discovery, schemas, and transports.
3. [SDK](sdk.md): implemented Go contracts, request flow, authentication, limits, and compatibility.
4. [Server](server.md): SDK-authored server composition, provider setup, and proposed server capabilities.
5. [Node](node.md): ordinary connected programs, current Go usage, and future authoring patterns.
6. [Runtime](runtime.md): proposed background servers/helpers, local resource access, enrollment, process lifetime, environments, and hosting.
7. [CLI](cli.md): proposed scaffolding and progressive discovery, followed by editing, lifecycle, key generation, and machine authorization.
8. [Security](security.md): current trust boundaries and proposed identities, delegation, credential lifecycle, and acceptance gates.

The current SDK is Go-only and local by default. It includes [durable node events](sdk.md#durable-events-between-go-nodes) and [explicit MCP-only HTTPS tunnels](../tunnel/README.md) for native remote MCP consumers. General discovery, an Alloy CLI, helpers, remote enrollment, and workload credential issuance are proposals. Package documentation owns detailed [provider integration examples](../provider/README.md), [native MCP gateway usage](../mcp/README.md), and [credential-storage contracts](../credentials/README.md); the [alpha examples](../examples/alpha/README.md) provide runnable workflows.

## Research

- [Roadmap and delivery research](research/roadmap-research.md): milestones, acceptance tests, benchmarks, alternatives, and primary sources.
- [Authentication and sandboxing](research/auth-and-sandboxing.md): runner/profile experiments, per-node credentials, and execution isolation.
- [Deployment research](research/deployment-research.md): platform constraints, existing-system integrations, and optional cloud onboarding.

## Prototypes

The [prototype examples](../examples/prototypes/README.md) document the exploratory server, in-memory events, and Codex and Browse/MCP experiments. They are separate from the current SDK and its alpha examples.
