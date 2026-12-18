# Harness profiles

Import `alloy/harness` to describe a Codex or OpenCode configuration. Register dependencies first, then call `srv.AddHarnessProfile`. Grant `Client.HarnessProfiles` and each referenced provider and MCP connection. Resolve with `n.HarnessProfile(ctx, name)`. The caller owns workspace creation, launch and sessions. See [profile composition](../server.md#harness-options-compose-approved-capabilities).

## Profile and options

```go
type Profile struct {
    Provider string
    MCP      []string
    Codex    *CodexOptions
    OpenCode *OpenCodeOptions
}
func (p Profile) Validate() error
```

Select exactly one options object. `Validate` checks the profile structure locally. It requires a valid provider name and unique, valid MCP names. Server registration checks that each dependency exists.

### Codex and OpenCode options

```go
type CodexOptions struct {
    Model          string
    SandboxMode    string
    ApprovalPolicy string
    WebSearchMode  string
    DisableShell   bool
}
type OpenCodeOptions struct {
    Model string
    API   OpenCodeAPI
}
type OpenCodeAPI string
const OpenAIResponses OpenCodeAPI = "openai-responses"
const OpenAIChatCompletions OpenCodeAPI = "openai-chat-completions"
```

- **Codex:** MCP names cannot contain dots. Omitted fields leave the native SDK defaults in effect. The server does not enforce process restrictions.
- **OpenCode:** supply a nonempty trimmed upstream model ID and one of the two API constants.

## Resolved connection

```go
type Connection struct {
    Profile  Profile
    Provider provider.Connection
    MCP      map[string]mcp.Connection
}
```

Connection values retain the existing Alloy token/grants, not upstream credentials; the provider/MCP fields are excluded from JSON. Resolution checks profile access plus every dependency, but does not establish a workspace, thread, or process.

### Codex handoff

Pass `conn.Profile.Codex` and the resolved connections to the application's native Codex runner. Serializing `conn` alone omits the connections. The [Alpha runner](../../examples/alpha/inference.md#run-codex-with-notion-mcp) explicitly passes settings over stdin to a JavaScript process. Keep that input out of logs.

### OpenCode rendering

Import `alloy/harness/opencode`:

```go
const TokenEnv = "ALLOY_CLIENT_TOKEN"
func Config(connection harness.Connection) ([]byte, error)
```

`Config` returns OpenCode V2 JSON for the selected model, provider protocol and MCP endpoints. It rejects a non-OpenCode profile or missing connection URLs. The caller writes the configuration and supplies `conn.Provider.Token()` as `ALLOY_CLIENT_TOKEN` to the native process. The JSON contains environment references only. See the [alpha relay](../../examples/alpha/events.md#run-the-codexopencode-event-relay).
