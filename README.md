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

- **Phase:** Working on a user/agent facing sdk that allows declaration of the personal intelligent alloy server and nodes to consume and commuinicate with these resources. Not a production ready system yet.
- **Current focus:** Robust event delivery systems for communication across nodes. Ideation on yaml based definition.
- **Next focus:** Event discovery, CLI, server owned cli resource discovery and auth, remote harness options
- **Direction:** A self-owned, distributed system that grows with you and utilizes the agents and tools you already use.

Start with the [product vision](docs/vision.md) and [documentation index](docs/README.md). Public research lives in `docs/research/`; private planning documents are intentionally excluded from the public docs index.

Runnable code lives in [examples/](examples/README.md), with the current SDK examples in `examples/alpha/`.

The experimental [TypeScript node SDK](sdk/typescript/README.md) connects to the Go server using a runtime-neutral Web API core, tested on Node.js, Bun and Deno. It resolves native provider/MCP/harness settings and handles durable events; applications still own execution, transport policy and supervision.

The macOS/Linux CLI is available with `go install ./cmd/alloy`. Run `alloy` for a live grouped overview, `alloy node create` for a portable project with metal-name suggestions, or `alloy --help` for commands. Nodes can run without a server prefix; a unique binding or the sole configured server selects their connection without implicit registration. Use `alloy <server> login all` to explicitly authenticate all configured services. See [CLI setup, inspection, JSON output, and trust boundaries](docs/cli.md#implemented-personal-local-servers).
