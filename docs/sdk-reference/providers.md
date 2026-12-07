# Package `provider` and integrations

Import `alloy/provider`. It describes fixed native HTTP connections, not an inference wrapper or model catalog. See [provider examples](../../provider/README.md) and [server forwarding](../server.md#native-http-gateway-behavior).

## Authentication callbacks

```go
type Authenticator func(request *http.Request) error
func APIKey(header, key string) (Authenticator, error)
func BearerToken(token string) (Authenticator, error)
type LoginOptions struct { Method string }
```

Authenticators are trusted concurrent-safe server code and may use the request context for refresh/cancellation. Helpers validate static bearer/header keys but do not obtain, persist, or renew them. `APIKey` requires a valid HTTP header name and a nonempty printable ASCII key without whitespace; use `BearerToken` for bearer authorization. `LoginOptions.Method` is integration-specific; OpenAI's empty method selects browser login.

## Config

```go
type Config struct {
    BaseURL         string
    Auth            Authenticator
    CheckAuth       func(context.Context) error
    Login           func(context.Context, LoginOptions) error
    Timeout         time.Duration
    MaxRequestBytes int64
}
```

- `BaseURL`: fixed upstream, HTTPS except explicitly configured literal-loopback HTTP; userinfo/query/fragment are rejected.
- `Auth`: required; applied after caller credentials/common auth headers/cookies are removed.
- `CheckAuth`: optional preflight; not necessarily remote validation.
- `Login`: optional explicit setup, never called by normal traffic or `Run`.
- `Timeout`: whole request including streamed output; zero selects one minute.
- `MaxRequestBytes`: buffered upload maximum; zero selects 1 MiB. Negative limits are rejected.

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
func WithAccount(name string) Option
func WithoutEnvironmentCredentials() Option
func LoginAPIKey(ctx context.Context, key string, options ...Option) error
func Logout(ctx context.Context, options ...Option) error
func Client(connection provider.Connection) native.Client
```

`Option` is the integration's configuration function type. `Provider` creates lazy server-owned auth; saved credentials take precedence over the `OPENAI_API_KEY` fallback unless disabled. `WithAccount` selects a separate named registration; verified ChatGPT identity is not silently replaced on re-login. Supported explicit methods are browser and token. `LoginAPIKey` saves protected input without overwriting a ChatGPT registration; `Logout` removes local credentials, not upstream authority or environment keys.

`Client` returns `github.com/openai/openai-go/v3.Client` using Alloy settings, no SDK retries, and cleared organization/project defaults. Account-login and API-key entitlements differ. See [setup constraints](../server.md#openai-login-and-the-minimal-example).

## Google Gemini Developer API

Import `alloy/provider/google`:

```go
func Provider() provider.Config
func Managed(store credentials.Store) (provider.Config, error)
func LoginAPIKey(ctx context.Context, store credentials.Store, value string) error
func Client(ctx context.Context, connection provider.Connection) (*genai.Client, error)
```

`Provider` reads `GOOGLE_API_KEY`, then `GEMINI_API_KEY`, lazily. `Managed` uses an explicitly injected persisted record with no environment fallback; `LoginAPIKey` validates/saves protected key input. Use `credentials.Delete` for local managed logout. Checks validate local availability/syntax, not remote validity/entitlement. Auth removes caller query credentials and user-project selection.

`Client` configures the native `google.golang.org/genai` SDK with explicit backend/endpoint and `v1beta`. No Vertex AI, Gemini Live, or browser login is implemented. Persistence is supported through `Managed`, not the zero-argument environment constructor.

## Anthropic API

Import `alloy/provider/anthropic`:

```go
func Provider() provider.Config
func Managed(store credentials.Store) (provider.Config, error)
func LoginAPIKey(ctx context.Context, store credentials.Store, value string) error
func Client(connection provider.Connection) native.Client
```

`Provider` lazily reads `ANTHROPIC_API_KEY`. Managed setup/deletion follow the Google helpers above, without environment fallback. Checks are local validation. Browser/Claude subscription login is not supported.

`Client` returns `github.com/anthropics/anthropic-sdk-go/v2.Client` without ambient environment credentials, profiles, custom headers, or endpoint overrides. Native callers own cancellation, stream cleanup, and retry policy; a connection has no background lifecycle.
