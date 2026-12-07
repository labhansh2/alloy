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
    Authentication  service.Auth
    AuthPolicy      service.Policy
    PrepareRequest  func(*http.Request)
    Auth            Authenticator
    CheckAuth       func(context.Context) error
    Login           func(context.Context, LoginOptions) error
    Timeout         time.Duration
    MaxRequestBytes int64
}
func FromHTTP(config service.HTTP) Config
```

- `BaseURL`: fixed upstream, HTTPS except explicitly configured literal-loopback HTTP; userinfo/query/fragment are rejected.
- `Authentication`: shared inline auth or named reference; mutually exclusive with legacy `Auth`, `CheckAuth`, and `Login`. See [service declarations](service.md).
- `AuthPolicy`: adapter-supported methods and defaults; `PrepareRequest` is a trusted adapter query/header-policy hook run before authentication, not serializable configuration.
- `Auth`: required on the legacy path; applied after caller credentials/common auth headers/cookies are removed.
- `CheckAuth`: optional preflight; not necessarily remote validation.
- `Login`: optional explicit setup, never called by normal traffic or `Run`.
- `Timeout`: whole request including streamed output; zero selects one minute.
- `MaxRequestBytes`: buffered upload maximum; zero selects 1 MiB. Negative limits are rejected.

`FromHTTP` maps a `service.HTTP` declaration to provider registration without changing native inference APIs or conferring HTTP grants. Known adapters supply fixed API-key application and setup defaults; unsupported method/header combinations fail registration.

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
func WithAuth(auth service.Auth) Option
func WithoutEnvironmentCredentials() Option
func LoginAPIKey(ctx context.Context, key string, options ...Option) error
func Logout(ctx context.Context, options ...Option) error
func Client(connection provider.Connection) native.Client
type Browser struct{}
```

`Option` is the integration's configuration function type. `WithAuth` selects declarative API-key, `Browser{}`, or trusted custom auth; API keys default to bearer application and the vendor key-creation URL, with no environment fallback. `Browser{}` (`AuthMethod: openai`) reuses the proprietary ChatGPT PKCE/OIDC/scopes/identity checks with a configuration-bound server store and profile-local host registration identity. It never reads legacy accounts or environment keys. Inspection does not renew; concurrent request refreshes coordinate through the store. Replacement still pins the verified subject. `WithAccount` selects an account storage slot; API-key slots do not verify identity. Use `server.LoginAuth`/`LogoutAuth` for declarations.

Without `WithAuth`, `Provider` retains legacy lazy auth: saved credentials take precedence over `OPENAI_API_KEY` unless fallback is disabled. Legacy account selection pins verified ChatGPT identity across re-login. Explicit legacy methods are browser and token. Standalone `LoginAPIKey` and `Logout` operate on legacy records, not declarative records; local deletion does not revoke upstream authority or remove environment keys.

`Client` returns `github.com/openai/openai-go/v3.Client` using Alloy settings, no SDK retries, and cleared organization/project defaults. Account-login and API-key entitlements differ. See [setup constraints](../server.md#openai-login-and-the-minimal-example).

## Google Gemini Developer API

Import `alloy/provider/google`:

```go
func Provider(options ...Option) provider.Config
func WithAuth(auth service.Auth) Option
func Managed(store credentials.Store) (provider.Config, error)
func LoginAPIKey(ctx context.Context, store credentials.Store, value string) error
func Client(ctx context.Context, connection provider.Connection) (*genai.Client, error)
```

With `WithAuth`, `Provider` selects declarative API-key or trusted custom auth, supplying `X-Goog-Api-Key` and setup defaults. Without options it reads `GOOGLE_API_KEY`, then `GEMINI_API_KEY`, lazily. `Managed` uses an explicitly injected legacy persisted record with no environment fallback; `LoginAPIKey` validates/saves protected key input. Use `credentials.Delete` for that managed helper, or server setup/logout methods for new declarations. Checks validate local availability/syntax, not remote validity/entitlement. All modes retain caller query-key and user-project sanitization.

`Client` configures the native `google.golang.org/genai` SDK with explicit backend/endpoint and `v1beta`. No Vertex AI, Gemini Live, or browser login is implemented. Persistence is supported through `Managed`, not the zero-argument environment constructor.

## Anthropic API

Import `alloy/provider/anthropic`:

```go
func Provider(options ...Option) provider.Config
func WithAuth(auth service.Auth) Option
func Managed(store credentials.Store) (provider.Config, error)
func LoginAPIKey(ctx context.Context, store credentials.Store, value string) error
func Client(connection provider.Connection) native.Client
```

With `WithAuth`, `Provider` selects declarative API-key or trusted custom auth, supplying `X-Api-Key` and setup defaults. Without options it lazily reads `ANTHROPIC_API_KEY`. Legacy managed helper setup/deletion follow the Google helpers above, without environment fallback; new declarations use server setup/logout methods. Checks are local validation. Browser/Claude subscription login is not supported.

`Client` returns `github.com/anthropics/anthropic-sdk-go/v2.Client` without ambient environment credentials, profiles, custom headers, or endpoint overrides. Native callers own cancellation, stream cleanup, and retry policy; a connection has no background lifecycle.
