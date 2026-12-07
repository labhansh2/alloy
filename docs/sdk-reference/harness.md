# Packages `harness` and `harness/opencode`

`alloy/harness` describes native settings resolved through an authorized server. It does not start/supervise harnesses, create workspaces, or own sessions. See [profile composition](../server.md#harness-options-compose-approved-capabilities).

## Profile and options

```go
type Profile struct {
    Provider string
    MCP      []string
    Codex    *CodexOptions
    OpenCode *OpenCodeOptions
}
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

func (p Profile) Validate() error
```

Exactly one of `Codex`/`OpenCode` is required. Provider/MCP names reference existing server registrations; MCP names must be unique, and Codex MCP names cannot contain dots. `Validate` checks structure without connecting/running anything; server registration separately resolves dependencies.

Codex fields are optional native defaults, not server-enforced process restrictions. OpenCode requires a nonempty trimmed upstream model ID and one of the supported provider API constants. Profiles do not implement a complete universal configuration layer.

## Resolved connection

```go
type Connection struct {
    Profile  Profile
    Provider provider.Connection
    MCP      map[string]mcp.Connection
}
```

Connection values retain the existing Alloy token/grants, not upstream credentials; the provider/MCP fields are excluded from JSON. Resolution checks profile access plus every dependency, but does not establish a workspace, thread, or process.

## OpenCode rendering

Import `alloy/harness/opencode`:

```go
const TokenEnv = "ALLOY_CLIENT_TOKEN"
func Config(connection harness.Connection) ([]byte, error)
```

Renders native OpenCode V2 JSON for the resolved model/protocol, provider, and remote MCP settings. Credential references use the environment variable, not an embedded token value. Writes no files and launches nothing; the caller owns workspace setup and lifecycle. See the [alpha relay](../../examples/alpha/events.md#run-the-codexopencode-event-relay).
