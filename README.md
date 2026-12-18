<div align="center">
  <h1>
    <img src="docs/assets/light.png#gh-light-mode-only" width="120" alt="Alloy Soft Coral logo, light mode">
    <img src="docs/assets/dark.png#gh-dark-mode-only" width="120" alt="Alloy Soft Coral logo, dark mode">
    <br>
    alloy
  </h1>
  <p>build distributed persistent intelligent systems</p>
</div>

### current status

**Research and prototyping — not production ready.**

**Go embedding is the development focus.** Build a capability server and its clients directly in Go, with durable events, native HTTP/provider/MCP connections, harness profiles, and encrypted credential storage. The public Go SDK and core runtime are the source of truth. Distributed capability hosts, skills, and callable agents remain future work.

### start with go

[Embed a server](server/README.md) and [connect a Go node](node/README.md). Trusted programs can connect by server name; give isolated workers their own credentials and grants. No CLI, project manifest, or `server.json` is required.

### experimental cli

The CLI, `server.json` and [TypeScript node SDK](sdk/typescript/README.md) are experimental. They may lag the Go SDK and are not guaranteed feature parity.

To try the CLI from this checkout on macOS/Linux with Go installed:

```sh
./scripts/install.sh
```

Installs Alloy, starts the default local server, and enables startup and crash recovery. Then run `alloy login` to connect your accounts.

[Documentation](docs/README.md) · [CLI](docs/cli.md) · [Go SDK](docs/sdk.md) · [Examples](examples/README.md) · [Vision](docs/vision.md)
