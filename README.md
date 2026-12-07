<div align="center">
  <h1>
    <img src="docs/assets/light.png#gh-light-mode-only" width="120" alt="Alloy Soft Coral logo, light mode">
    <img src="docs/assets/dark.png#gh-dark-mode-only" width="120" alt="Alloy Soft Coral logo, dark mode">
    <br>
    alloy
  </h1>
  <p>build an intelligent system that grows with you</p>
</div>

### current status

- **Phase:** Research and prototyping; implemented Go server, local CLI, and experimental TypeScript node SDK. Not production ready.
- **Current foundation:** Durable node events, native provider/MCP gateways, harness profiles, and encrypted credential storage.
- **Server authoring:** JSON-first definitions and CLI-owned service/auth setup support native HTTP, providers, MCP, and basic harness composition. Skills, callable agents, distributed capability hosts, gRPC, and server-side CLI access remain later proposals; see the [architectural boundaries](docs/architecture.md#architectural-boundaries).
- **Direction:** A self-owned, distributed system that grows with you and utilizes the agents and tools you already use.

Start with the [product vision](docs/vision.md) and [documentation index](docs/README.md). Public research lives in `docs/research/`; private planning documents are intentionally excluded from the public docs index.

Runnable code lives in [examples/](examples/README.md), with the current SDK examples in `examples/alpha/`.

For programming concepts, start with the [SDK guide](docs/sdk.md); exact declarations and defaults live in the [API reference](docs/sdk-reference/README.md).

The experimental [TypeScript node SDK](sdk/typescript/README.md) connects to the Go server using a runtime-neutral Web API core, tested on Node.js, Bun and Deno. It resolves native provider/MCP/harness settings and handles durable events; applications still own execution, transport policy and supervision.

The macOS/Linux CLI is available with `go install ./cmd/alloy`. Run `alloy` for a live grouped overview, `alloy node create` for a portable project with metal-name suggestions, or `alloy --help` for commands. Nodes can run without a server prefix; a unique binding or the sole configured server selects their connection without implicit registration. Use `alloy <server> login all` to explicitly authenticate all configured services. See [CLI setup, inspection, JSON output, and trust boundaries](docs/cli.md#implemented-personal-local-servers).
