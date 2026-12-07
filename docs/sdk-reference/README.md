# SDK API reference

Reference for the exported APIs in this checkout, adapted from the main worktree's formerly local-only reference and checked against current source. This is not a published stability or production-readiness guarantee. Go imports use this repository's module path, `alloy`; examples assume execution in that module or a configured module replacement.

Start with the [SDK guide](../sdk.md) for concepts and short examples. Use these pages for signatures, fields, defaults, and lifecycle contracts:

- [`alloy/server`](server.md): construction, registration, grants, authentication, events, and tunnels.
- [`alloy/node`](node.md): connection settings, native resources, events, project definitions, and optional sessions.
- [`alloy/service`](service.md): HTTP declarations/connections, shared authentication, optional named profiles, and trusted drivers.
- [`alloy/provider` and integrations](providers.md): configuration, native clients, and managed API-key helpers.
- [`alloy/mcp`](mcp.md): Streamable HTTP settings, connection clients, and upstream OAuth.
- [`alloy/harness` and `harness/opencode`](harness.md): profiles and native configuration rendering.
- [`alloy/credentials`](credentials.md): opaque records, locking, encrypted storage, and local deletion.
- [`alloy/tunnel` and `tunnel/ngrok`](tunnel.md): opener/session contracts and installed-ngrok integration.
- [Experimental TypeScript API](typescript.md): node consumer, connections, profiles, events, and errors.

Implementation explanations belong in [Servers](../server.md), [Nodes](../node.md), and [Security](../security.md), not in a parallel internal SDK API. [Architecture](../architecture.md) owns system relationships and open distribution questions. `internal/` packages are not public extension points. Native provider/MCP SDK operations are documented by their upstream projects; Alloy does not redefine them.

To inspect source declarations, run `go doc -all alloy/server` (or another package) from the repository root. TypeScript exports are defined in [`sdk/typescript/src/index.ts`](../../sdk/typescript/src/index.ts). Keep this reference aligned with those declarations; CLI JSON definitions and proposed YAML forms are separate from these language APIs.
