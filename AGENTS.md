# Alloy

> an engine that lets you build an intelligent system that is distrubuted and evolves with you over time

### core goals:

- give your intelligence a free space to evolve and adapt to your ways
- making personal intelligence self owned and distributed
- provide a way to curb redundance in setups and deployement
- super fast and secure transfer of information
- language, runtime, os, provider and harness agnostic

### non goals:

- not replace current agentic paradigms and toolings but complement them
- not replace interfaces or fight the ai interfacing products and conventions
- not impose bias on how personal intelligent systems should grow or behave

### thinking principles

- ai doesn't have to store what it learned about you in only text, vectors and graphs; written software and code can provide a more sophisticated way to store its learning about you and adaptation of your habits
- we create a space for this learnings to grow and execute in distributes space with access to tools necessary to execute, store and communicate these learnings

### status:

- in reserch and protoyping phase. refer current plans in @docs/
- `8ee5fce` the pivot - commit when we planned to go from a simple project to build a personal automation

### rules:

- use @alloy-formatting to make sure code is formatted after code change thread completion
- keep documentation changes attached to the existing authoritative topic and its structure; do not add summaries or links to `README.md` files just because there is room. Update an index only when required to repair navigation or explicitly requested. Prefer editing/replacing/deleting redundant or stale material over appending scattered notes; create a new document only for a distinct topic and link it from the relevant existing document.

### codebase layout and ownership

- `server/`: capability registration, client grants, request authorization/routing, and shared authentication lifecycle coordination.
- `node/`: client-side capability resolution, native connection settings, and event operations; nodes do not receive upstream credentials.
- `provider/`, `service/`, `mcp/`: public connection/auth declarations and protocol adapters. Provider packages supply defaults and native SDK configuration; MCP retains its protocol-specific authorization and session policy.
- `internal/wire/`: shared server/node routes, messages, and protocol limits. Older revisions use `internal/*/wire`; consolidate those contracts here rather than add more per-resource wire packages. Wire contracts do not implement forwarding or grant access.
- `internal/http/`: shared outbound HTTP, credential application, key/OAuth mechanics, and the HTTP/provider forwarding gateway. Keep service-specific policy outside these shared mechanics.
- `internal/mcp/`: MCP-specific discovery, authorization policy, and forwarding. Reuse shared HTTP/auth mechanics without dropping MCP resource/audience or session checks.
- `credentials/`, `internal/credentialstore/`: injectable locked-store contracts and shared encrypted persistence; no vendor login policy.
- `internal/serverdefinition/`, `cmd/alloy/`: declarative validation/composition and CLI authoring, lifecycle management, and explicit interactive setup. Definitions contain configuration, not secrets or executable extensions.
- `harness/`, `internal/events/`, `sdk/`: native harness-profile configuration, durable event coordination/storage, and cross-language SDKs/protocol fixtures, respectively.
- `docs/`: architectural intent and implemented contracts. Start with [architecture](docs/architecture.md), [server behavior](docs/server.md), and the [SDK reference](docs/sdk-reference/README.md); distinguish proposals from implemented behavior.

### integration boundaries

- Presets supply defaults and narrowly scoped service policy. They must reuse shared authentication and forwarding mechanics. Go registration and JSON composition must not implement competing behavior.
- Keep resource registration, upstream authentication, and Alloy client authorization separate. Registering a resource or sharing an auth profile never grants client access.
- Setup is explicit through the CLI or embedding caller. Ordinary requests and inspection must never open browsers or prompt; inspection must not renew credentials or contact upstreams.
- Keep this ownership map current when boundaries change; it is not a detailed file inventory or a claim that every cleanup has landed.
