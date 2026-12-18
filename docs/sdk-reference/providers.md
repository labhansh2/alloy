# Package `provider` and integrations

Import `alloy/provider`. It describes fixed native HTTP connections, not an inference wrapper or model catalog. See [provider examples](../../provider/README.md) and [server forwarding](../server.md#native-http-gateway-behavior).

## Authentication helpers

```go
type Authenticator func(request *http.Request) error
func APIKey(header, key string) (Authenticator, error)
func BearerToken(token string) (Authenticator, error)
```

These helpers validate static bearer/header keys for trusted driver code; they do not register authentication or obtain, persist, or renew credentials. Resource authentication is declared under `service` and uses `server.LoginAuth`.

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

- `BaseURL`: fixed upstream, HTTPS except explicitly configured literal-loopback HTTP; userinfo/query/fragment are rejected.
- `Auth`: required inline declaration or named reference. See [service declarations](service.md).
- `AuthPolicy`: adapter-supported methods and API-key defaults.
- `RequiredRequest`: preset sanitization merged with the embedded HTTP `Request`; configured policy cannot disable it.
- `Request` and `Verify`: common bounded request policy and optional safe upstream check.
- `Timeout`: whole request including streamed output; zero selects one minute.
- `MaxConcurrentRequests`: includes streams per provider; zero selects 32, maximum 1024. Excess requests receive 503.
- `MaxRequestBytes`: buffered upload maximum; zero selects 1 MiB. Negative limits are rejected.

Use `custom.Provider(service.HTTP{...})` for custom registration. Known adapters supply API-key application/setup defaults without rejecting an explicitly configured standard OAuth flow. Configuration does not assert that a vendor accepts that flow. Unsupported protocol/header combinations fail registration.

Built-in adapters share `provider.Option` and delegate declaration assembly to `FromPreset`. It accepts catalog adapter IDs such as `openai`, `google`, or `opencode-go`, preserves required sanitization, and panics on an unknown ID. Endpoint/auth/policy defaults have one internal registry; declaration assembly stays at the public boundary. Native OpenAI-compatible SDK setup lives under `internal/provider` and receives resolved settings, not public connection types.

## Custom upstreams and gateway presets

Use `custom.Provider` from `alloy/provider/custom` and `srv.AddProvider` to expose your own upstream to native SDKs:

```go
err := srv.AddProvider("internal-inference", custom.Provider(service.HTTP{
    BaseURL: "https://inference.example.com/v1",
    Auth: service.APIKey{Header: "Authorization", SetupURL: "https://inference.example.com/keys"},
    Timeout: 30 * time.Second,
    MaxRequestBytes: 1 << 20,
    MaxConcurrentRequests: 16,
}))
```

The version 1 JSON equivalent is a provider resource with an endpoint and explicit auth. Omit `adapter`:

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

The name is the first argument to `AddProvider`; it is independent of the URL. Custom providers use exactly the common `service.HTTP` declaration: URL, auth, bounded request policy, optional verification, and limits. Nothing is inferred from an environment variable. Validation happens during registration. API keys, public-client OAuth, named profiles, explicit no-auth, and trusted Go custom drivers are supported.

Clients need a provider grant and resolve the connection with `node.Provider`. Use the returned Alloy base URL and token with a native SDK that speaks the upstream's API; a custom URL does not imply OpenAI compatibility. The CLI composes custom provider resources through this same constructor. JSON supplies credential header/setup guidance on its `auth` declaration; trusted custom auth drivers are Go-only dependencies, not serializable configuration.

Every built-in provider has a public Go adapter and a matching `alloy.<name>` JSON preset. OpenAI, Google, and Anthropic use the same preset registry and API-key lifecycle as the other providers. The registry supplies each provider's endpoint, credential header, and setup URL to both SDK registration and CLI configuration.

All adapters expose `Provider()`, `WithAuth(...)`, and a native `Client` helper. OpenAI-compatible gateways use the existing OpenAI Go SDK; Google and Anthropic retain their own native clients. For OpenCode Go, use `opencode.Go()` instead of `opencode.Provider()`.

```go
import "alloy/provider/openrouter"

err := srv.AddProvider("router", openrouter.Provider())
// After resolving "router" through node.Provider:
client := openrouter.Client(connection)
```

Use `openrouter.WithAuth(service.APIKey{Source: service.Environment("OPENROUTER_API_KEY")})` to select an explicit environment source.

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

Choose models and operations supported by the upstream. The presets do not translate payloads, import keys, select models, or configure the OpenCode harness. For a vendor's different protocol or base URL, declare a custom upstream. See [CLI authoring](../cli.md#capability-authoring) for commands.

## Connection

```go
func NewConnection(baseURL, token string) Connection
func (c Connection) BaseURL() string
func (c Connection) Token() string
func (c Connection) HTTPClient() *http.Client
```

`NewConnection` packages settings only; prefer `node.Provider` for authorized resolution. URL points at Alloy; token retains existing client grants, not upstream authority or a newly narrowed grant. `HTTPClient` supplies no auth, rejects redirects/environment proxies, and has a one-minute total timeout. Configure the native SDK's token explicitly or use an integration helper. `String()`/`GoString()` redact credentials.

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

Like the other provider adapters, `Provider()` uses a managed API key. Pass `WithAuth(service.APIKey{Source: service.Environment("OPENAI_API_KEY")})` to use an explicit server environment variable. Use `server.LoginAuth` and `LogoutAuth` for declarative registrations.

For [Sign in with ChatGPT plan usage](https://developers.openai.com/siwc/token-sharing-open-source), select the declarative policy:

```go
srv := server.New(server.WithName("my-server"))
err := srv.AddProvider("openai", openai.Provider(openai.WithSIWC()))
// After checking err, call srv.LoginAuth(ctx, service.LoginOptions{}, "provider/openai").
```

`openai.SIWCDriver` is the `openai_siwc` setup/policy identifier selected by `WithSIWC()` and accepted by CLI JSON. `WithSIWC()` and `SIWCAuth()` return a `service.OAuth` declaration configured over the shared OAuth engine; embedded servers do not register a custom driver. The preset supplies the fixed OpenAI issuer and client policy values, while the shared engine provides server-issued registration, host binding, signed identity verification, plan-permission requirements, token renewal, and request restrictions. The CLI composes the same declaration.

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

`Client` configures the native `google.golang.org/genai` SDK with explicit backend/endpoint and `v1beta`. No Vertex AI, Gemini Live, or browser login is implemented.

## Anthropic API

Import `alloy/provider/anthropic`:

```go
func Provider(options ...Option) provider.Config
func WithAuth(auth service.Auth) Option
func Client(connection provider.Connection) native.Client
```

API keys use `X-Api-Key`. The default key is managed; use `WithAuth(service.APIKey{Source: service.Environment("ANTHROPIC_API_KEY")})` for an explicit environment source. Inject stores through `server.WithCredentialStore`; setup uses `LoginAuth`.

`Client` returns `github.com/anthropics/anthropic-sdk-go/v2.Client` without ambient environment credentials, profiles, custom headers, or endpoint overrides. Native callers own cancellation, stream cleanup, and retry policy; a connection has no background lifecycle.
