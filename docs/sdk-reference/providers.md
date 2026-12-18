# Inference providers

Import `alloy/provider` for configuration and connection values. Register a [preset or custom endpoint](#custom-upstreams-and-gateway-presets) with `srv.AddProvider`, grant its name in `server.Client.Providers`, then call `n.Provider`. Choose a native client matching the upstream protocol. Alloy forwards the request without translating models or payloads.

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

- `AuthPolicy` sets permitted methods and API-key header and setup defaults. A preset defaults to a managed key. Use `WithAuth` to select an [authentication declaration](authentication.md). An upstream may reject a method even if the declaration is valid.
- `RequiredRequest` preserves mandatory stripping and fixed header values when merging the operator's `Request` settings.
- `FromPreset` accepts a catalog ID such as `"openai"` or `"opencode-go"` without the JSON `alloy.` prefix. Unknown IDs panic. Prefer the typed adapters below for a known provider.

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

## Custom upstreams and gateway presets

### Built-in adapters

Import the package matching the catalog ID under `alloy/provider/`. The adapters expose `Provider(options ...Option) provider.Config`, `WithAuth(auth service.Auth) Option` and a native `Client` helper. `Option` aliases `provider.Option`. Both OpenCode presets use `alloy/provider/opencode`: `Provider()` selects Zen and `Go()` selects the Go plan.

```go
// Imports: "alloy/provider/openrouter" and "alloy/service".
err := srv.AddProvider("router", openrouter.Provider(
    openrouter.WithAuth(service.APIKey{Source: service.Environment("OPENROUTER_API_KEY")}),
))
```

The following names are the JSON `use` values. See [CLI authoring](../cli.md#capability-authoring) for shell syntax. The first three providers have dedicated [OpenAI](#openai), [Google](#google-gemini-developer-api) and [Anthropic](#anthropic-api) sections. The remaining adapters configure the OpenAI Go client with the indicated endpoint.

- `alloy.openai` (`alloy/provider/openai`) — `https://api.openai.com/v1`; bearer API key and the native OpenAI API.
- `alloy.google` (`alloy/provider/google`) — `https://generativelanguage.googleapis.com`; `X-Goog-Api-Key` and the native Gemini API.
- `alloy.anthropic` (`alloy/provider/anthropic`) — `https://api.anthropic.com`; `X-Api-Key` and the native Anthropic API.
- [`alloy.xai`](https://docs.grok.com/developers/quickstart) (`alloy/provider/xai`) — `https://api.x.ai/v1`; OpenAI Responses API.
- [`alloy.openrouter`](https://openrouter.ai/docs/api/reference/overview) (`alloy/provider/openrouter`) — `https://openrouter.ai/api/v1`; OpenAI-compatible Chat Completions and [Responses](https://openrouter.ai/docs/quickstart).
- [`alloy.vercel`](https://vercel.com/docs/ai-gateway/sdks-and-apis/openai-chat-completions) (`alloy/provider/vercel`) — `https://ai-gateway.vercel.sh/v1`; AI Gateway's OpenAI-compatible Chat Completions and [Responses](https://vercel.com/docs/ai-gateway/sdks-and-apis/responses).
- [`alloy.opencode-zen`](https://opencode.ai/docs/console/harnesses/#base-urls) (`alloy/provider/opencode`) — `https://opencode.ai/inference/openai/v1`; OpenCode Console's pay-as-you-go inference (Zen), using OpenAI Chat Completions or Responses.
- [`alloy.opencode-go`](https://opencode.ai/docs/console/go/#where-can-i-use-it) (`alloy/provider/opencode`) — `https://opencode.ai/inference/go/openai/v1`; the separate Go plan, using OpenAI Chat Completions or Responses. For coding-agent requests, send your agent's user agent and a stable `x-opencode-session` per conversation, or use a client whose native session header Go recognizes.
- [`alloy.groq`](https://console.groq.com/docs/openai) (`alloy/provider/groq`) — `https://api.groq.com/openai/v1`; OpenAI-compatible Chat Completions, subject to Groq's documented feature differences.
- [`alloy.deepseek`](https://api-docs.deepseek.com/) (`alloy/provider/deepseek`) — `https://api.deepseek.com`; OpenAI-compatible Chat Completions.

### Custom endpoint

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

## OpenAI

Import `alloy/provider/openai`:

```go
func Provider(options ...Option) provider.Config
func WithAuth(auth service.Auth) Option
func WithSIWC() Option
func SIWCAuth() service.OAuth
const SIWCDriver = "openai_siwc"
func Client(connection provider.Connection) native.Client
```

Like the other provider adapters, `Provider()` uses a managed API key. Pass `WithAuth(service.APIKey{Source: service.Environment("OPENAI_API_KEY")})` to use an explicit server environment variable. Use `Server.LoginAuth` and `LogoutAuth` for declarative registrations.

### Sign in with ChatGPT

For [Sign in with ChatGPT plan usage](https://developers.openai.com/siwc/token-sharing-open-source), select the declarative policy:

```go
srv := server.New(server.WithName("my-server"))
err := srv.AddProvider("openai", openai.Provider(openai.WithSIWC()))
// After checking err, call srv.LoginAuth(ctx, service.LoginOptions{}, "provider/openai").
```

`openai.SIWCDriver` is the `openai_siwc` setup/policy identifier selected by `WithSIWC()` and accepted by CLI JSON. `SIWCAuth()` returns the `service.OAuth` declaration. `WithSIWC()` returns an `Option` that selects it. Both use the [shared OAuth policy](authentication.md#oauth-policy). The preset supplies the fixed OpenAI issuer and client policy values, while the shared engine provides server-issued registration, host binding, signed identity verification, plan-permission requirements, token renewal, and request restrictions. The CLI composes the same declaration.

Each managed auth profile holds one selected ChatGPT registration. The policy persists the issued client and host IDs, validates the signed identity and plan-use permissions, and renews tokens without prompting. Alloy logout clears local tokens and retains the registration; revoke the upstream connection in ChatGPT settings. API-key and generic OAuth records are not imported.

Use SIWC for the authenticated user's own Alloy application on a runtime they control. The policy supports `GET /v1/models` and `POST /v1/responses`. Pick a model from the ChatGPT catalog and use streaming Responses with `store: false`. Availability depends on OpenAI's preview and the selected account or workspace.

`Client` returns `github.com/openai/openai-go/v3.Client` using Alloy settings, no SDK retries, and cleared organization/project defaults. For the CLI-composed SIWC login and node flow, see the [CLI auth smoke example](../../examples/cli-auth-smoke/README.md). The server guide's [OpenAI example](../server.md#openai-login-and-the-minimal-example) uses an API key, not SIWC.

## Google Gemini Developer API

Import `alloy/provider/google`:

```go
func Provider(options ...Option) provider.Config
func WithAuth(auth service.Auth) Option
func Client(ctx context.Context, connection provider.Connection) (*genai.Client, error)
```

API keys use `X-Goog-Api-Key`. The default key is managed; use `WithAuth(service.APIKey{Source: service.Environment("GOOGLE_API_KEY")})` for an explicit environment source (or name `GEMINI_API_KEY` if that is the variable you provisioned). All auth choices preserve Google query-key and user-project sanitization. Inject stores through `server.WithCredentialStore`; setup uses `LoginAuth`.

`Client` configures the native `google.golang.org/genai` SDK with explicit backend/endpoint and `v1beta`. This helper targets the Gemini Developer API. It does not configure Vertex AI, Gemini Live or a Google login flow.

## Anthropic API

Import `alloy/provider/anthropic`:

```go
func Provider(options ...Option) provider.Config
func WithAuth(auth service.Auth) Option
func Client(connection provider.Connection) native.Client
```

API keys use `X-Api-Key`. The default key is managed; use `WithAuth(service.APIKey{Source: service.Environment("ANTHROPIC_API_KEY")})` for an explicit environment source. Inject stores through `server.WithCredentialStore`; setup uses `LoginAuth`.

`Client` returns `github.com/anthropics/anthropic-sdk-go/v2.Client` without ambient environment credentials, profiles, custom headers, or endpoint overrides. Native callers own cancellation, stream cleanup, and retry policy; a connection has no background lifecycle.

## Authentication helpers

```go
type Authenticator func(request *http.Request) error
func APIKey(header, key string) (Authenticator, error)
func BearerToken(token string) (Authenticator, error)
```

`APIKey` writes the supplied value directly to the selected header. `BearerToken` prefixes the value with `Bearer ` in `Authorization`. Use these helpers inside trusted driver code; they do not register authentication or obtain, persist, or renew credentials. Resource authentication is declared under `service` and uses `Server.LoginAuth`.
