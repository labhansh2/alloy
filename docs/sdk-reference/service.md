# Package `service`

Import `alloy/service`. Data-only declarations describe upstream HTTP/authentication; runtime stores and trusted Go drivers are injected separately. See the [HTTP/auth guide](../../service/README.md) for examples and [server lifecycle](../server.md#common-service-and-setup-lifecycle) for mechanics. The CLI's JSON compiler maps supported built-ins into these APIs without importing executable/custom driver bindings.

## HTTP declaration and connection

```go
type HTTP struct {
    BaseURL         string
    Auth            Auth
    Request         RequestPolicy
    Verify          *Verification
    Timeout         time.Duration
    MaxRequestBytes int64
    MaxConcurrentRequests int
}
type Auth interface { AuthMethod() string }

func NewConnection(baseURL, token string) Connection
func (c Connection) BaseURL() string
func (c Connection) HTTPClient() *http.Client
```

Register through `server.AddHTTP`; grant access through `server.Client.HTTP`; resolve through `node.HTTP`. `BaseURL` requires HTTPS or literal-loopback HTTP, with no userinfo/query/fragment or traversal-style path. Explicit supported auth is required. Zero limits select a one-minute deadline, a 1 MiB upload limit, and 32 concurrent exchanges per registration. Negative limits and `MaxConcurrentRequests` above 1024 are rejected. Streams count through completion. Excess requests receive 503 before buffering or upstream authentication.

`NewConnection` packages settings, not an access check. A resolved base URL ends in `/` and targets Alloy's gateway, never upstream directly. `HTTPClient` injects the existing Alloy token only below that gateway origin/path, rejects ambiguous paths/host overrides/redirects, and disables environment proxies. It has no client-wide timeout; callers own deadlines and stream cleanup. `String`/`GoString` redact authority. Every gateway exchange rechecks grants/expiry/revocation.

## Request policy and verification

```go
type RequestPolicy struct {
    SetHeaders map[string]string
    StripHeaders []string
    StripQuery []string
}
type Verification struct {
    Method string
    Path string
}
type VerificationResult struct {
    State string
    CheckedAt time.Time
    Method string
    Path string
    StatusCode int
}
```

Policy runs after common caller-authority stripping and before server credential injection. Static headers must be nonsecret; credential, cookie, forwarding, host, transport, and protocol-control headers cannot be set. The selected credential header is also forbidden. There are no templates, scripts, destination rewrites, or credential-bearing query settings. Preset sanitization cannot be disabled by an overlay.

`Verify` optionally declares a safe relative GET/HEAD operation under `BaseURL`; GET is the default. No universal provider probe is assumed. Explicit setup checks configured operations; candidate managed keys must pass before persistence. A later probe failure never rolls back OAuth refresh authority. `VerifyAuth` initiates an explicit check with the same policy/authentication, a 10-second limit, 64-KiB response bound, and no redirects. Bodies and secrets are not exposed in results.

Evidence is process-local and scoped to the resource/configuration/effective credential. States are `verified` (2xx), `rejected` (401), `forbidden` (403), `unavailable` (other statuses or network failure), `unconfigured`, `unknown`, and `stale`. A successful operation proves only that operation at that time, not all permissions, billing, or future access. Ordinary 401/403 responses record passive evidence without retries or credential deletion. Inspection reads cached evidence only; changed/expired credentials make it stale. Custom-driver evidence is reported stale because Alloy cannot identify an opaque driver's effective authority. There is no periodic polling.

## Built-in authentication

```go
type Source struct {
    Type string
    Env  string
}
func Managed() Source
func Environment(name string) Source

type APIKey struct {
    Header   string
    Source   Source
    SetupURL string
}
type OAuth struct {
    Source           Source
    Issuer           string
    AuthorizationURL string
    TokenURL         string
    ClientID         string
    RedirectURL      string
    Scopes           []string
    Resource         string
    Policy           *OAuthPolicy
}
type OAuthPolicy struct {
    Method             string
    Dynamic            *OAuthDynamicClient
    Identity           *OAuthIdentity
    RequiredScopes     []string
    Token              OAuthTokenPolicy
    AllowedRequests    []OAuthRequest
    RetainRegistration bool
}
type OAuthDynamicClient struct {
    CallbackPath    string
    InitialClientID string
    AgentHintParam  string
    AgentHint       string
}
type OAuthIdentity struct {
    JWKSURL     string
    HostIDParam string
}
type OAuthTokenPolicy struct {
    MaxLifetime          time.Duration
    RequireExpiry        bool
    RequireRefreshToken  bool
    RequireRotation      bool
    RequireScopeResponse bool
}
type OAuthRequest struct {
    Method string
    Path   string
}
type NoAuth struct{}
```

- `Managed()` selects encrypted Alloy-owned storage; the zero `Source` defaults to managed. Supply `server.WithName` or an explicit store dependency. There is no environment fallback.
- `Environment(name)` selects exactly that server-side variable and saves no managed record. Names must match `[A-Za-z_][A-Za-z0-9_]*`; unknown/contradictory source settings fail validation.
- `APIKey.Header` is explicit for generic HTTP; known adapters supply their supported default. `Authorization` means bearer application; vendor key headers remain supported. Go registration and JSON definitions validate the effective header, including named profile applications, before setup. Header names must be valid HTTP tokens and cannot occupy transport, cookie, forwarding, or protocol control fields. Keys must be nonempty printable ASCII without whitespace. `SetupURL` is optional approved HTTPS/literal-loopback guidance, not automatic key issuance.
- `OAuth` requires managed storage and either a registered public `ClientID` with a fixed literal-loopback HTTP `RedirectURL` (explicit valid port and nonempty unambiguous path), or a `Policy.Dynamic` server-issued client over an ephemeral loopback callback. Supply `Issuer` for OAuth metadata discovery or both explicit authorization/token endpoints. If issuer and endpoints are all supplied, endpoints must use its origin. `Scopes` are copied; `Resource` optionally supplies a resource indicator. Only authorization code/S256 PKCE and public-client token requests are supported. MCP uses its own [authorization declaration](mcp.md#declarative-mcp-authorization).
- `Policy` is optional and contains configuration only, never credential state. `Method` optionally labels setup/status inspection; authentication still uses `AuthMethod: oauth`. `Dynamic` captures a public client identifier issued during authorization and reuses it for later sign-ins; its callback path is fixed while the loopback port is ephemeral. `Identity` requires an approved issuer, persists a host identifier, and verifies signed ID tokens against an issuer-origin `JWKSURL`, binding reauthorization to the same subject. `RequiredScopes` must also be requested; a grant without them may persist identity registration but clears bearer authority and remains setup-required. `Token` bounds issued/refreshed lifetimes and optionally requires server expiry, a refresh token, rotation on refresh, and a granted-scope response. `AllowedRequests` restricts credentials to exact method/path operations on `Resource`; empty allows any authenticated request to the resource. `RetainRegistration` makes logout clear tokens, scope, and ID token while preserving host/client/subject registration metadata instead of deleting the record.
- `NoAuth` explicitly declares an unauthenticated upstream, subject to adapter support. Alloy grants and credential stripping still apply; omitted/missing auth never means anonymous fallback.

These declarations implement `AuthMethod`: `api_key`, `oauth`, and `none`. `Policy.Method` changes only the reported setup method; authorization remains generic OAuth. Only supported concrete declarations are accepted; arbitrary implementations of `Auth` do not register custom behavior. JSON `oauth` stays a static registered public client; built-in policies such as `openai_siwc` map to these declarations in Go.

## Optional named sharing and adapter policy

```go
type Reference struct {
    Profile string
    Apply   []Application
}
type Application struct { Header string }
func Header(name string) Application
func Bearer() Application
func Use(profile string, application ...Application) Reference

type Policy struct {
    Methods      []string
    APIKeyHeader string
    SetupURL     string
    Account      string
}
```

`Reference` (`AuthMethod: reference`) selects a previously registered `server.AddAuth` declaration. References cannot chain. `Use` permits at most one application, for API-key profiles only; `Bearer()` is `Header("Authorization")`. A profile's explicit application cannot be overridden incompatibly.

Compatible key sharing requires the same origin, source, account slot, and header application. OAuth, MCP, and custom drivers additionally bind the exact endpoint/configuration. Sharing is never inferred from names or accounts, and confers no Alloy grants. Inline record IDs are `http/<name>`, `provider/<name>`, and `mcp/<name>`; named declarations use their profile ID. New records bind authority to configuration and refuse incompatible reuse/overwrite; setup-URL edits do not invalidate keys. Renaming an inline resource is not a credential migration.

`Policy` is adapter metadata: supported method names, API-key application/setup defaults, and an optional account storage slot. A nonempty `Methods` list rejects unsupported methods. A declared key header must match a nonempty adapter `APIKeyHeader`. Account labels do not verify upstream identity. Generic HTTP accepts supported built-ins but does not detect whether the upstream actually supports a selected method.

## Setup, status, and errors

```go
type Setup struct {
    Method      string
    URL         string
    Environment string
}
type Status struct {
    State string
    Setup Setup
    Verification *VerificationResult
}
type LoginOptions struct {
    Replace     bool
    ReadSecret  func(context.Context) (string, error)
    OpenBrowser func(context.Context, string) error
}
var ErrSetupRequired error
var ErrUnavailable error
var ErrVerificationFailed error
```

States are `ready`, `renewal_required`, `setup_required`, `unavailable`, `not_required`, and `unknown` (MCP-native before negotiation). Inspection reads local state only: presence does not prove remote entitlement, and renewal is not performed by inspection. `LoginOptions` applies to explicit [server setup](server.md#explicit-authentication), never ordinary requests. Default key input is hidden on terminals and bounded on stdin. Custom input/browser callbacks must honor their context and keep secrets out of errors/logs. `Replace` is supported by managed keys and generic OAuth; MCP authorization retains its own documented limits.

`LoginAuth` preserves `ErrSetupRequired`, `ErrUnavailable`, and `ErrVerificationFailed` through sanitized errors; use `errors.Is`. Unavailability does not authorize deleting saved authority, switching sources/accounts, or prompting during traffic. HTTP gateway errors remain sanitized native responses, not these Go error values.

## Trusted driver dependency

```go
type Custom struct { Driver string }
type Driver interface {
    Inspect(context.Context) (Status, error)
    Login(context.Context, LoginOptions) error
    Authenticate(*http.Request) error
}
type LogoutDriver interface {
    Logout(context.Context) error
}
type BearerCredentialSource interface {
    CurrentBearerCredential(context.Context) (string, error)
}
type ResponseObserver interface {
    ObserveResponse(ctx context.Context, status int, challenges []string) error
}
type DriverConfig struct {
    Endpoint string
    Store    credentials.Store
}
type DriverFactory func(DriverConfig) (Driver, error)
```

`Custom` (`AuthMethod: custom`) references a factory injected through `server.WithAuthDriver`. Construction must be side-effect-free. `Store` is configuration-bound and supplied when `WithName` or a store injection is configured; external-source drivers may receive nil. Drivers are trusted Go application code. Implementations must support concurrent calls, honor context cancellation and deadlines, and keep secrets, signed URLs and challenges out of errors and logs. Only explicit login may prompt. Inspection reads local state; authentication may renew under coordinated storage.

**Request signing.** After upload limits, routing, caller-authority removal, MCP session mapping and static policy, `Authenticate` sees the prepared method, URL, host, headers and content length. Read `Body` directly or call `GetBody` for a fresh reader and close it. Both work for empty uploads and GET/HEAD verification probes. Caller request trailers are discarded. Never retain the request. Replacing or consuming the reader does not change the forwarded bytes. The transport receives no replay factory.

Apply credential headers and, for HTTP/providers, optional query credentials or signatures. Sign the final values you set. Alloy checks the destination and method after authentication and preserves MCP's exact URL and protected metadata. Failure stops the send. No application rewrite follows signing. Go controls wire framing, header serialization and defaults, connection handling and protocol negotiation; use the URL authority when Host is empty. Compatibility with any particular signing scheme is untested.

**Optional capabilities:**

- `LogoutDriver` overrides local deletion for explicit managed logout. Failure returns a sanitized error without deleting the record as a fallback.
- `BearerCredentialSource` supplies the complete current Authorization header value, including the Bearer prefix, during HTTP/provider evidence comparison. It must never renew or contact upstreams. Missing capability, read failure or changed credentials make cached results stale.
- `ResponseObserver` applies only to MCP forwarding. Migrate the previous implicit `ObserveResponse(*http.Response) error` method to the signature above. The driver receives the exchange context, final status and a private copy of WWW-Authenticate values before filtering and session commitment. Treat challenges as sensitive. Failure produces a generic 502 without replay. Native MCP separately checks initialization results and preserves the response stream. HTTP/provider passive evidence uses status and request identity internally; probes record status only.
