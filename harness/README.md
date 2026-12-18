# Configure a native harness

Use `alloy/harness` to share a provider and optional MCP connections with a Codex or OpenCode runner. The application owns the workspace, process and session.

## Register a profile

Start with the [embedded server](../server/README.md#register-a-resource-and-a-client). After registering the provider and before adding the worker, choose one of these profiles. Replace `selected-model` with a model available to the upstream account.

### Codex

```go
// Import "alloy/harness".
if err := srv.AddHarnessProfile("research", harness.Profile{
    Provider: "openai",
    Codex:    &harness.CodexOptions{Model: "selected-model"},
}); err != nil {
    return err
}
```

### OpenCode

```go
if err := srv.AddHarnessProfile("research", harness.Profile{
    Provider: "openai",
    OpenCode: &harness.OpenCodeOptions{
        Model: "selected-model",
        API:   harness.OpenAIResponses,
    },
}); err != nil {
    return err
}
```

Choose the API supported by the upstream. See [native options](../docs/sdk-reference/harness.md#codex-and-opencode-options) for the supported protocols and defaults.

## Grant and resolve

Add `HarnessProfiles: []string{"research"}` alongside the worker's `Providers: []string{"openai"}` grant. To include tools, register an MCP endpoint first and add its name to both the profile's and the client's `MCP` lists. Missing dependency grants prevent resolution.

On the [Go node](../node/README.md):

```go
conn, err := n.HarnessProfile(ctx, "research")
if err != nil {
    return err
}
```

- **Codex:** pass `conn.Profile.Codex`, `conn.Provider` and `conn.MCP` to your runner. Serializing `conn` alone omits the connections. The [Alpha runner](../examples/alpha/inference.md#run-codex-with-notion-mcp) hands settings to a JavaScript process over stdin.
- **OpenCode:** import `alloy/harness/opencode` and call `opencode.Config(conn)`. Check the error, write the returned JSON to the workspace's `opencode.json`, and supply `conn.Provider.Token()` as `opencode.TokenEnv` in the child environment. See the [relay example](../examples/alpha/events.md#run-the-codexopencode-event-relay).

Keep credentials out of logs and command arguments. The runner receives the client's existing Alloy authority. Use a dedicated scoped client when launching a separate process.
