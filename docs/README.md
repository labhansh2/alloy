# Alloy documentation

Start with [vision](vision.md) for the purpose of Alloy, [architecture](architecture.md) for the broad design, or the [SDK guide](sdk.md) for programming concepts and examples. The [API reference](sdk-reference/README.md) covers exact current declarations and defaults. Proposed behavior is explicitly labeled; a command or diagram in a proposal is not an available product feature. Private planning documents are excluded from this index.

## Core documents

Each topic has a primary home; related documents link there rather than repeat its detailed contract:

1. [Vision](vision.md): product goals, intended experience, and non-goals.
2. [Architecture](architecture.md): system structure, capability and communication boundaries, messaging, discovery, and open distribution decisions.
3. [SDK guide](sdk.md) and [API reference](sdk-reference/README.md): concepts and short examples, with separate package signatures, fields, defaults, and contracts.
4. [Server](server.md): implemented Go composition and provider/MCP setup; canonical draft JSON-first definition and proposed service lifecycle.
5. [Node](node.md): ordinary connected programs, current Go usage, and future authoring patterns.
6. [CLI](cli.md): implemented local servers, portable node projects, foreground runs, grouped inspection, Bubble Tea overview, and explicit service login; future discovery, key issuance, and machine authorization follow separately.
7. [Security](security.md): current trust/access boundaries, data and credential handling, known limits, and proposed provisioning/delegation requirements.

The runtime/embedding SDK is Go and local by default; the CLI composes a fixed catalog from private JSON configuration today. An experimental [TypeScript node SDK](../sdk/typescript/README.md) consumes the same server from Node.js, Bun and Deno using an explicit trusted fetch transport. Implemented features include [durable node events](sdk.md#durable-events-between-go-nodes), the macOS/Linux CLI, and [MCP-only HTTPS tunnels](../tunnel/README.md). General JSON resource authoring, capability discovery, callable agents, distributed hosts, pairing, and workload credential issuance remain proposals. Package documentation owns detailed [provider examples](../provider/README.md), [native MCP usage](../mcp/README.md), and [credential storage](../credentials/README.md); [alpha examples](../examples/alpha/README.md) provide runnable workflows.

Implemented Go [native HTTP and shared auth](../service/README.md) declarations are documented separately from the proposed general server definition. Inline authentication is the default; named sharing is optional.

## Research

The selected next authoring direction is [one JSON server definition](server.md#proposed-json-first-server-definition) edited directly or through the CLI, with shared auth declarations and selective setup. It is not yet a general implemented schema; the CLI's current private JSON configuration is narrower. Go embedding remains supported, while separate language-specific declaration SDKs are not required. Distributed capabilities and remote provisioning are documented future requirements, not part of the first local service-definition milestone.

- [Roadmap and delivery research](research/roadmap-research.md): milestones, acceptance tests, benchmarks, alternatives, and primary sources.
- [Authentication and sandboxing](research/auth-and-sandboxing.md): runner/profile experiments, per-node credentials, and execution isolation.
- [Deployment research](research/deployment-research.md): platform constraints, existing-system integrations, and optional cloud onboarding.
