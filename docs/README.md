# Alloy documentation

Choose a starting point:

- **Build an application in Go:** [embed a server](../server/README.md), [connect a node](../node/README.md), consult the [API reference](sdk-reference/README.md) or run the [examples](../examples/README.md).
- **Connect from TypeScript:** use the experimental [TypeScript node SDK](../sdk/typescript/README.md) to consume a Go server with explicit credentials.
- **Manage a local daemon:** the experimental [CLI and `server.json`](cli.md) may lag the Go SDK.
- **Understand the system:** [architecture](architecture.md), [SDK guide](sdk.md), [server behavior](server.md), [nodes](node.md) and [security](security.md).

## Integration guides

[HTTP and authentication](../service/README.md) · [Providers](../provider/README.md) · [MCP](../mcp/README.md) · [Harness profiles](../harness/README.md) · [Credential storage](../credentials/README.md) · [Tunnels](../tunnel/README.md)

## Design and history

The [vision](vision.md) describes where Alloy is heading. Explore proposals for [discovery and distribution](architecture.md#proposed-communication-and-discovery), [agent execution](server.md#proposed-capabilities), [node declarations](node.md#proposed-optional-node-declarations), [SDK improvements](sdk.md#proposed-sdk-improvements), [CLI workflows](cli.md#proposed-workflows) and [remote access](security.md#proposed-service-authentication-and-remote-provisioning).

For implementation history, see the archived [gateway](archive/plans/http-gateway.md) and [Go embedding](archive/plans/go-embedding.md) plans.
