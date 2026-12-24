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

### current development priorities

- **Go embedding is the focus.** The public Go SDK and core runtime are the source of truth for Alloy's capabilities. Make core functionality usable directly from Go without requiring the CLI or `server.json`.
- **Maintain TypeScript as a thin node client and a check on protocol portability.** Go owns server behavior, policy, grants, credential handling and resource composition. Node SDKs handle transport, validation, safe local credential binding and idiomatic access to native settings. Keep harness execution, vendor SDK dependencies and vendor-specific configuration logic out of the client core.
- For each change, distinguish a new resource behind an existing operation from a change to the node contract. Adding a server preset should require no client release. For shared contract changes, review both Go and TypeScript consumers, update affected fixtures in `sdk/protocol/` and exercise both clients against the Go server. Explain intentional differences. Full Go API parity is not a goal.
- **The CLI and `server.json` remain experimental and may stay stale.** Avoid parity work unless requested. If core changes break these interfaces, adapt, simplify or remove affected functionality to keep the repository buildable. Preserve security and data integrity, report lost functionality and avoid compatibility layers solely for these interfaces.
- Keep Go primitives modular so future interfaces can build on them. Support procedural hooks and trusted runtime dependencies where useful without requiring every Go capability to have a JSON representation.
- Test design decisions against real use cases. Start with a concrete workflow and check how easily it can evolve, reuse capabilities and operate within explicit permissions.

### platform portability

- Keep Windows cross-compilation in CI (`GOOS=windows GOARCH=amd64 go build ./...`) to catch build regressions. A successful build alone does not establish runtime compatibility.
- Isolate OS-specific behavior within the package that owns it. Use Go build tags or platform-specific filenames where needed.
- Introduce a platform abstraction only when there is a concrete second implementation to support.

### status and architectural policy

- Alloy is in the research and implementation phase. Use `docs/README.md` for current guides and `docs/sdk-reference/` for shipped APIs.
- Backward compatibility is not required unless explicitly specified. Breaking internal and public contracts is acceptable when justified by a clearer design.
- Existing implementations, tests, and package boundaries are evidence of the current design, not immutable requirements.
- Prefer evolving or consolidating existing abstractions over introducing competing ones. Establish one authoritative owner per responsibility.
- Migrate affected consumers and remove superseded implementations within the same task. Do not introduce compatibility layers, fallback paths, or transitional wrappers without justification.
- Preserve required functionality, security guarantees, and data integrity. Breaking compatibility does not authorize destructive data changes or weakened security.
- Refactoring necessary for the requested change is in scope; unrelated refactoring is not. Propose significant redesigns outside the authorized scope before implementing them.

### rules

- Use `@alloy-formatting` to format code after code-change thread completion.
- Use the `architectural-evolution` skill before changes to abstractions, contracts, subsystem ownership, or cross-package behavior. Use `architectural-review` before completing such changes. Neither is necessary for isolated fixes that do not affect architecture.
- Write `docs/` for people using and understanding Alloy. Explain the vision, architecture, implementation and trade-offs with concrete scenarios, public API examples and enough setup context to follow each page on its own. Keep proposals in the relevant topic document under clearly labeled headings, distinct from implemented behavior.
- Put setup, commands, practical examples and troubleshooting in the owning package or directory `README.md`. Keep runnable workflows with their examples. Use `docs/sdk-reference/` for precise public contracts: signatures, defaults, validation, errors and guarantees.
- Repeat context, examples and important constraints wherever they help a reader. Keep overlapping descriptions consistent and link to deeper treatments. Repair links when moving content.

### current codebase layout and ownership

Alloy is still taking shape. This map describes the current stage, not a rigid or final architecture. Package layout and responsibility boundaries are provisional and may change when a clearer design emerges. Do not preserve a boundary merely because it is listed here; update this guidance and the owning docs when the design changes. Structural flexibility does not weaken authorization or credential-safety requirements.

- `server/`: capability registration, client grants, request authorization/routing, and shared authentication lifecycle coordination. `http_connection.go` registers HTTP and provider gateways and tracks verification evidence per resource.
- `node/`: client-side capability resolution, native connection settings, and event operations; nodes do not receive upstream credentials.
- `provider/`, `service/`, `mcp/`: public connection/auth declarations and protocol adapters. Provider packages supply defaults, declarative policy, and native SDK configuration; shared preset metadata and policy values live in `internal/provider/presets/`. MCP retains its protocol-specific authorization and session policy.
- `internal/localstate/`: durable storage namespace ownership, private resource discovery, name reservations and generation checks. `server.Run` owns the same-user publication lifecycle. The CLI owns project management and separate control records.
- `internal/wire/`: shared server/node routes, messages, and protocol limits. Older revisions use `internal/*/wire`; consolidate those contracts here rather than add more per-resource wire packages. Wire contracts do not implement forwarding or grant access.
- `internal/http/`: shared outbound HTTP, credential application, key/OAuth mechanics, and the shared HTTP, provider and MCP forwarding engine. Keep service-specific policy outside these shared mechanics.
- `internal/mcp/`: MCP-specific discovery, authorization, exact-resource and metadata policy, session admission and translation, and server-owned stdio process lifecycle and relay. Supply HTTP forwarding decisions to the shared HTTP gateway; preserve resource and audience checks.
- `credentials/`, `internal/credentialstore/`: injectable locked-store contracts and shared encrypted persistence; no vendor login policy.
- `internal/serverdefinition/`, `cmd/alloy/`: declarative validation/composition and CLI authoring, lifecycle management, and explicit interactive setup. Definitions contain configuration, not secrets or executable extensions.
- `harness/`, `internal/events/`, `sdk/`: native harness-profile configuration, durable event coordination/storage, and cross-language SDKs/protocol fixtures, respectively.
- `docs/`: [architecture](docs/architecture.md), [server behavior](docs/server.md), [SDK design](docs/sdk.md) and [public contracts](docs/sdk-reference/README.md). Keep the reference aligned with the implemented API as the design evolves.

### architectural evolution

This project is under active development. Existing implementations are not immutable architectural contracts.

- Do not assume backward compatibility is required unless explicitly specified.
- Before introducing a new abstraction, inspect existing abstractions that serve similar responsibilities.
- Prefer evolving, consolidating, or replacing existing implementations over introducing parallel implementations.
- When a new design supersedes an existing design, migrate its consumers and remove the superseded implementation within the same task.
- Do not introduce compatibility layers, deprecated interfaces, fallback implementations, or transitional wrappers without explicit justification.
- Treat overlapping abstractions, duplicated responsibilities, and multiple sources of truth as architectural defects.
- Prefer breaking internal contracts over accumulating unnecessary architectural complexity.
- Preserve required functionality, security guarantees, and data integrity, not necessarily existing implementation patterns.
- If a change requires a significant architectural redesign, propose it before implementation.
- Do not perform unrelated refactoring.

A feature is not complete merely because it works. It must integrate coherently into the overall architecture.

### integration boundaries

- Presets supply defaults and narrowly scoped service policy. They must reuse shared authentication and forwarding mechanics. Go registration and JSON composition must not implement competing behavior.
- Keep resource registration, upstream authentication, and Alloy client authorization separate. Registering a resource or sharing an auth profile never grants client access.
- Setup is explicit through the CLI or embedding caller. Ordinary requests and inspection must never open browsers or prompt; inspection must not renew credentials or contact upstreams.
- Keep this ownership map current when boundaries change; it is not a detailed file inventory or a claim that every cleanup has landed.
