# Harness profiles

Import `alloy/harness`. A profile pairs registered connections with one set of native options. See [profile composition](../server.md#harness-options-compose-approved-capabilities) and the [registration guide](../../harness/README.md).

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

Codex options are passed through to the caller. See [runner configuration for both harnesses](../../harness/README.md#grant-and-resolve).

### OpenCode rendering

Import `alloy/harness/opencode`:

```go
const TokenEnv = "ALLOY_CLIENT_TOKEN"
func Config(connection harness.Connection) ([]byte, error)
```

`Config` returns OpenCode V2 JSON for the selected model, provider protocol and MCP endpoints. It rejects a non-OpenCode profile or missing connection URLs. The JSON references `TokenEnv` for credentials. Rendering performs no file or process operations.
