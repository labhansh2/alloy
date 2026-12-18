# Inference providers

Use `alloy/provider` to expose a fixed inference endpoint. Choose a [preset](#provider-presets) or a [custom endpoint](#custom-endpoint), register it with `srv.AddProvider` and grant the resource name in `server.Client.Providers`. The node [resolves a connection](#connection) and uses the upstream's native SDK. Alloy forwards requests without translating models or payloads.

## Provider presets

Each preset supplies the upstream endpoint, API-key header and setup guidance. Import `alloy/provider/<package>` using the package name before the dot in the Go column. For example, `openrouter.Provider()` comes from `alloy/provider/openrouter`.

| JSON `use`           | Go constructor          | Native Go SDK | Upstream endpoint                            | API-key header   |
| -------------------- | ----------------------- | ------------- | -------------------------------------------- | ---------------- |
| `alloy.anthropic`    | `anthropic.Provider()`  | Anthropic     | `https://api.anthropic.com`                  | `X-Api-Key`      |
| `alloy.deepseek`     | `deepseek.Provider()`   | OpenAI        | `https://api.deepseek.com`                   | `Authorization`  |
| `alloy.google`       | `google.Provider()`     | Google Gen AI | `https://generativelanguage.googleapis.com`  | `X-Goog-Api-Key` |
| `alloy.groq`         | `groq.Provider()`       | OpenAI        | `https://api.groq.com/openai/v1`             | `Authorization`  |
| `alloy.openai`       | `openai.Provider()`     | OpenAI        | `https://api.openai.com/v1`                  | `Authorization`  |
| `alloy.opencode-go`  | `opencode.Go()`         | OpenAI        | `https://opencode.ai/inference/go/openai/v1` | `Authorization`  |
| `alloy.opencode-zen` | `opencode.Provider()`   | OpenAI        | `https://opencode.ai/inference/openai/v1`    | `Authorization`  |
| `alloy.openrouter`   | `openrouter.Provider()` | OpenAI        | `https://openrouter.ai/api/v1`               | `Authorization`  |
| `alloy.vercel`       | `vercel.Provider()`     | OpenAI        | `https://ai-gateway.vercel.sh/v1`            | `Authorization`  |
| `alloy.xai`          | `xai.Provider()`        | OpenAI        | `https://api.x.ai/v1`                        | `Authorization`  |

### Register a preset

All preset packages expose the same registration API. `opencode.Go(options ...Option)` selects the Go plan and accepts the same options as `opencode.Provider()` (Zen).

```go
type Option = provider.Option
func Provider(options ...Option) provider.Config
func WithAuth(auth service.Auth) Option
```

The default is a managed API key. Configure `server.WithName` or [inject a store](credentials.md) and use [explicit login](server.md#explicit-authentication). The server applies `Authorization` keys as bearer tokens. To read a specific server environment variable instead, pass `WithAuth`:

```go
// Imports: "alloy/provider/openrouter" and "alloy/service".
err := srv.AddProvider("router", openrouter.Provider(
    openrouter.WithAuth(service.APIKey{Source: service.Environment("OPENROUTER_API_KEY")}),
))
```

Here `router` is the resource name used in grants and node resolution. `openrouter` is the preset ID used by `provider.FromPreset`. In [CLI definitions](../cli.md#capability-authoring), the corresponding `use` value is `alloy.openrouter`.

### Preset-specific behavior

- **Google:** the gateway removes the caller's `key` and `access_token` query parameters and `X-Goog-User-Project` header before applying any selected authentication method.
- **OpenAI:** [Sign in with ChatGPT](#sign-in-with-chatgpt) is an additional authentication option with a restricted set of operations.
- **OpenCode:** [Go](https://opencode.ai/docs/console/go/#where-can-i-use-it) and [Zen](https://opencode.ai/docs/console/harnesses/#base-urls) use separate endpoints. For coding-agent requests on Go, supply the agent's user agent and a stable `x-opencode-session` per conversation, or a recognized native session header.

## Config

```go
type Config struct {
    service.HTTP
    AuthPolicy      service.Policy
    RequiredRequest service.RequestPolicy
}
type Option func(*service.Auth)
func WithAuth(auth service.Auth) Option
func FromPreset(name string, options ...Option) Config
```

`Config` embeds [service.HTTP](service.md#http-declaration-and-connection). It inherits request policy, optional verification and limits: one minute, 1 MiB per upload and 32 concurrent exchanges by default. The per-registration concurrency range is 1–1024. Zero selects defaults. A full gateway returns 503.

- `AuthPolicy` sets permitted methods and API-key header and setup defaults. Use `WithAuth` to select an [authentication declaration](authentication.md). An upstream may reject a method even if the declaration is valid.
- `RequiredRequest` preserves mandatory stripping and fixed header values when merging the operator's `Request` settings.
- `FromPreset` accepts a catalog ID such as `"openai"` or `"opencode-go"` without the JSON `alloy.` prefix. Unknown IDs panic. Prefer the typed adapters above for a known provider.

## Custom endpoint

Import `alloy/provider/custom`:

```go
func Provider(config service.HTTP) provider.Config
```

With a server configured for managed credentials:

```go
err := srv.AddProvider("internal-inference", custom.Provider(service.HTTP{
    BaseURL: "https://inference.example.com/v1",
    Auth: service.APIKey{Header: "Authorization", SetupURL: "https://inference.example.com/keys"},
    Timeout: 30 * time.Second,
    MaxRequestBytes: 1 << 20,
    MaxConcurrentRequests: 16,
}))
```

In `server.json`, place this resource under `resources.internal-inference`. Omit `adapter` and `use`:

```json
{
  "kind": "provider",
  "endpoint": "https://inference.example.com/v1",
  "auth": {
    "driver": "api_key",
    "apply": { "type": "header", "name": "Authorization" },
    "setup": { "url": "https://inference.example.com/keys" }
  },
  "limits": {
    "timeout_seconds": 30,
    "max_request_bytes": 1048576,
    "max_concurrent_requests": 16
  }
}
```

The resource name is independent of the endpoint. Any [HTTP auth declaration](authentication.md) can be used in Go. JSON supports built-ins and profile references; driver factories are Go dependencies. A custom URL implies no particular inference protocol.

## Connection

```go
func NewConnection(baseURL, token string) Connection
func (c Connection) BaseURL() string
func (c Connection) Token() string
func (c Connection) HTTPClient() *http.Client
```

Resolve with `n.Provider(ctx, name)` to check access. `NewConnection` only packages the supplied settings.

- `BaseURL()` points to Alloy. `Token()` exposes the client's existing Alloy authority. Treat it as a secret even though `String()` and `GoString()` redact it.
- `HTTPClient()` has a one-minute total timeout, disables environment proxies and rejects redirects. **It does not attach the token.** Use a native adapter's `Client` helper or configure the SDK's URL and token yourself.

### Native client helpers

Use the preset's package to construct the client. Each helper configures the Alloy endpoint and token and disables SDK retries. The caller owns deadlines and stream cleanup.

```go
// On a node with a grant for the "router" registration above.
connection, err := n.Provider(ctx, "router")
if err != nil {
    return err
}
client := openrouter.Client(connection)
```

| SDK                                                     | Helper signature                                                                     | Configuration                                                                                                       |
| ------------------------------------------------------- | ------------------------------------------------------------------------------------ | ------------------------------------------------------------------------------------------------------------------- |
| OpenAI (`github.com/openai/openai-go/v3`)               | `Client(connection provider.Connection) openai.Client`                               | All eight OpenAI SDK presets use this helper. It clears organization and project defaults.                          |
| Anthropic (`github.com/anthropics/anthropic-sdk-go/v2`) | `Client(connection provider.Connection) anthropic.Client`                            | Ignores ambient credentials, profiles, custom headers and endpoint overrides.                                       |
| Google Gen AI (`google.golang.org/genai`)               | `Client(ctx context.Context, connection provider.Connection) (*genai.Client, error)` | Selects the Gemini Developer API and `v1beta`. Check the returned error. Vertex AI and Gemini Live are unsupported. |

Return types in the table refer to the upstream SDK packages. Sharing a client library does not guarantee the same models or operations. Check the upstream API before choosing Responses or Chat Completions: [DeepSeek](https://api-docs.deepseek.com/), [Groq](https://console.groq.com/docs/openai), [OpenRouter](https://openrouter.ai/docs/api/reference/overview), [Vercel](https://vercel.com/docs/ai-gateway/sdks-and-apis/openai-chat-completions) and [xAI](https://docs.grok.com/developers/quickstart).

## Sign in with ChatGPT

Import `alloy/provider/openai` for these additional authentication options:

```go
func WithSIWC() Option
func SIWCAuth() service.OAuth
const SIWCDriver = "openai_siwc"
```

For [Sign in with ChatGPT plan usage](https://developers.openai.com/siwc/token-sharing-open-source), select the declarative policy:

```go
srv := server.New(server.WithName("my-server"))
err := srv.AddProvider("openai", openai.Provider(openai.WithSIWC()))
// After checking err, call srv.LoginAuth(ctx, service.LoginOptions{}, "provider/openai").
```

`openai.SIWCDriver` is the `openai_siwc` setup/policy identifier selected by `WithSIWC()` and accepted by CLI JSON. `SIWCAuth()` returns the `service.OAuth` declaration. `WithSIWC()` returns an `Option` that selects it. Both use the [shared OAuth policy](authentication.md#oauth-policy). The preset supplies the fixed OpenAI issuer and client policy values, while the shared engine provides server-issued registration, host binding, signed identity verification, plan-permission requirements, token renewal, and request restrictions. The CLI composes the same declaration.

Each managed auth profile holds one selected ChatGPT registration. The policy persists the issued client and host IDs, validates the signed identity and plan-use permissions, and renews tokens without prompting. Alloy logout clears local tokens and retains the registration; revoke the upstream connection in ChatGPT settings. API-key and generic OAuth records are not imported.

Use SIWC for the authenticated user's own Alloy application on a runtime they control. The policy supports `GET /v1/models` and `POST /v1/responses`. Pick a model from the ChatGPT catalog and use streaming Responses with `store: false`. Availability depends on OpenAI's preview and the selected account or workspace.

For the CLI-composed SIWC login and node flow, see the [CLI auth smoke example](../../examples/cli-auth-smoke/README.md). The server guide's [OpenAI example](../server.md#openai-login-and-the-minimal-example) uses an API key, not SIWC.

## Authentication helpers

```go
type Authenticator func(request *http.Request) error
func APIKey(header, key string) (Authenticator, error)
func BearerToken(token string) (Authenticator, error)
```

`APIKey` writes the supplied value directly to the selected header. `BearerToken` prefixes the value with `Bearer ` in `Authorization`. Use these helpers inside trusted driver code; they do not register authentication or obtain, persist, or renew credentials. Resource authentication is declared under `service` and uses `Server.LoginAuth`.
