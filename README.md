<div align="center">
  <h1>
    <img src="docs/assets/light.png#gh-light-mode-only" width="120" alt="Alloy Soft Coral logo, light mode">
    <img src="docs/assets/dark.png#gh-dark-mode-only" width="120" alt="Alloy Soft Coral logo, dark mode">
    <br>
    alloy
  </h1>
  <p>buid distributed persistent intelligent systems</p>
</div>

### current status

**Research and prototyping — not production ready.**

Implemented: a Go server, local CLI, experimental TypeScript node SDK, durable events, native HTTP/provider/MCP connections, harness profiles, and encrypted credential storage. Distributed capability hosts, skills, and callable agents remain future work.

### install

From this checkout on macOS/Linux, with Go installed:

```sh
./scripts/install.sh
```

Installs Alloy, starts the default local server, and enables startup and crash recovery. Then run `alloy login` to connect your accounts.

[Documentation](docs/README.md) · [CLI](cmd/alloy/README.md) · [SDK](docs/sdk.md) · [Examples](examples/README.md) · [Vision](docs/vision.md)
