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

The initial macOS/Linux CLI is available with `go install ./cmd/alloy`. Run `alloy` to create and start your first personal local server, or `alloy --help` for commands. See [CLI setup, authentication, and trust boundaries](docs/cli.md#implemented-personal-local-servers).
