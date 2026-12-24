# Upstream authentication

Import `alloy/service`. Choose one `Auth` value for each resource. The server validates the selection, coordinates setup and supplies credentials to the gateway. [Client grants](server.md#registration-and-grants) decide which Alloy clients can use the resource.

- **API key or fixed bearer:** [APIKey](#api-keys) with managed storage or an explicit environment variable.
- **MCP over HTTP:** omit `Auth` for [native negotiation](mcp.md#native-negotiation) or select an explicit [MCP authorization mode](mcp.md#declarative-mcp-authorization). Stdio commands reject `Auth`.
- **Browser login:** [OAuth](#oauth) for HTTP services and providers.
- **Shared setup:** [Use](#optional-named-sharing-and-adapter-policy) a compatible named profile.
- **Custom exchange or signing:** inject a [trusted Go driver](#trusted-driver-dependency).
- **Public upstream:** select `NoAuth{}`. This still requires Alloy access.

## Built-in authentication

```go
type Auth interface { AuthMethod() string }
type NoAuth struct{}
```

The server accepts supported concrete declarations. Implementing `AuthMethod` alone does not register behavior. The built-in method names are `api_key`, `oauth` and `none`. Missing credentials never switch a protected declaration to `none`.

### API keys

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
```

- `Managed()` selects encrypted Alloy-owned storage; the zero `Source` defaults to managed. Supply `server.WithName` or an explicit store dependency. There is no environment fallback.
- `Environment(name)` selects exactly that server-side variable and saves no managed record. Names must match `[A-Za-z_][A-Za-z0-9_]*`; unknown/contradictory source settings fail validation.
- `APIKey.Header` is explicit for generic HTTP; known adapters supply their supported default. `Authorization` means bearer application; vendor key headers remain supported. Go registration and JSON definitions validate the effective header, including named profile applications, before setup. Header names must be valid HTTP tokens and cannot occupy transport, cookie, forwarding, or protocol control fields. Keys must be nonempty printable ASCII without whitespace. `SetupURL` is optional approved HTTPS/literal-loopback guidance, not automatic key issuance.

### OAuth

```go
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
```

Use managed storage and authorization code with S256 PKCE. Choose one public client configuration:

- For a registered client, supply `ClientID` and an HTTP literal-loopback `RedirectURL` with an explicit port and safe callback path.
- For server-issued registration in Go, use `Policy.Dynamic` and omit both static fields. See [Sign in with ChatGPT](providers.md#sign-in-with-chatgpt).

Set `Issuer` for discovery or specify both authorization and token endpoints. When an issuer and explicit endpoints are supplied, the endpoints must use the issuer origin. `Scopes` are copied. `Resource` can specify a resource indicator. The JSON `oauth` driver accepts a registered client; the `openai_siwc` preset supplies its own policy. Device flow, confidential clients and client credentials are unsupported.

### OAuth policy

```go
type OAuthPolicy struct {
    Method             string
    Dynamic            *OAuthDynamicClient
    Identity           *OAuthIdentity
    RequiredScopes     []string
    Token              OAuthTokenPolicy
    AllowedRequests    []OAuthRequest
    RetainRegistration bool
}
```

`Method` labels setup and inspection; the auth method stays `oauth`. `RequiredScopes` must be among the requested scopes. A grant missing required scopes can preserve identity registration but cannot provide bearer access. `RetainRegistration` clears tokens, scope and ID token on logout while keeping host, client and subject metadata.

```go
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
```

`Dynamic` takes an initial public client ID and a fixed callback path on an ephemeral loopback port. The issued client ID is reused. Supply the optional agent hint parameter and value together. `Identity` requires an approved issuer, a host ID parameter and a JWKS URL on that issuer's origin. It verifies signed ID tokens and binds subsequent login to the same subject.

```go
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
```

`MaxLifetime` defaults to 366 days. A nonzero value must be between one second and 366 days. The remaining flags require explicit expiry, a refresh token, a changed refresh token on renewal, or granted scope information at login.

`AllowedRequests` restricts credential application to exact uppercase method and absolute path pairs. A nonempty list requires `Resource`. With no rules this policy imposes no operation filter.

## Optional named sharing and adapter policy

Use `srv.AddAuth("work", service.APIKey{})` to declare a managed key once. Set `Auth: service.Use("work", service.Bearer())` on each compatible resource. Supply `server.WithName` or an injected store when constructing the server.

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

`Reference` (`AuthMethod: reference`) selects a previously registered `Server.AddAuth` declaration. References cannot chain. `Use` permits at most one application, for API-key profiles only; `Bearer()` is `Header("Authorization")`. A profile's explicit application cannot be overridden incompatibly.

Compatible key sharing requires the same origin, source, account slot, and header application. OAuth, MCP, and custom drivers additionally bind the exact endpoint/configuration. Sharing is never inferred from names or accounts, and confers no Alloy grants. Inline record IDs are `http/<name>`, `provider/<name>`, and `mcp/<name>`; named declarations use their profile ID. Records bind authority to configuration and reject incompatible reuse; setup-URL edits do not invalidate keys. Renaming an inline resource is not a credential migration.

`Policy` is adapter metadata: supported method names, API-key application/setup defaults, and an optional account storage slot. A nonempty `Methods` list rejects unsupported methods. A declared key header must match a nonempty adapter `APIKeyHeader`. Account labels do not verify upstream identity. Generic HTTP accepts supported built-ins but does not detect whether the upstream actually supports a selected method.

## Setup, status, and errors

```go
type Setup struct {
    Method      string
    URL         string
    Environment string
}
type Status struct {
    State        string
    Setup        Setup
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

Inspect a resource with [Server.AuthStatus](server.md#explicit-authentication). Local availability and [verification evidence](service.md#interpret-the-result) answer different questions:

- `ready`: credentials are available locally. Entitlement is still an upstream decision.
- `renewal_required`: inspection did not renew. Request-time authentication may refresh.
- `setup_required`: run explicit setup. `unavailable`: the check or credential backend failed.
- `not_required`: no credentials needed. `unknown`: native MCP has not finished negotiation.

Only explicit login may use `ReadSecret` or `OpenBrowser`. Default key input is hidden on a terminal and bounded on stdin. Honor cancellation and keep secrets and consent URLs out of logs. `Replace` is supported for managed keys and generic OAuth; MCP requires explicit logout and setup.

A new managed key must pass each configured HTTP/provider check for the profile, including checks for resources that share it. Alloy runs each check at most once per setup attempt, before saving the key. User input and probes run outside the record lock. A probe failure, cancellation before the save, or a conflicting credential change leaves the candidate unsaved and does not publish its results. After a successful save, Alloy reports success for that profile and publishes the original results as per-resource evidence. A late response for a replaced managed key cannot overwrite evidence for the current key.

When setup reuses a stored key or uses an environment key, Alloy runs each configured check once against existing authority. A check failure does not change that authority. With no checks configured, key setup makes no upstream requests. [`Server.VerifyAuth`](server.md#explicit-authentication) always performs a fresh probe when a check is configured.

Use `errors.Is` on setup failures. `ErrSetupRequired` calls for user action. `ErrUnavailable` may be transient; preserve the record and source. `ErrVerificationFailed` means a configured check did not establish access. Native gateway calls return HTTP responses.

## Trusted driver dependency

```go
type Custom struct { Driver string }
type DriverConfig struct {
    Endpoint string
    Store    credentials.Store
}
type DriverFactory func(DriverConfig) (Driver, error)
type Driver interface {
    Inspect(context.Context) (Status, error)
    Login(context.Context, LoginOptions) error
    Authenticate(*http.Request) error
}
```

`Custom` (`AuthMethod: custom`) references a factory injected through `server.WithAuthDriver`. Construction must be side-effect-free. `DriverConfig.Endpoint` is the approved upstream. `DriverConfig.Store` is bound to the configuration when the server has `WithName` or an injected store. Drivers using external sources must handle a nil store. Drivers are trusted Go application code. Implementations must support concurrent calls, honor context cancellation and deadlines, and keep secrets, signed URLs and challenges out of errors and logs. Only explicit login may prompt. Inspection reads local state; authentication may renew under coordinated storage.

`Inspect` is called synchronously by [startup diagnostics](server.md#running-the-server) and by explicit `Server.AuthStatus`. It must return promptly when its supplied context ends, including while waiting on a store or another dependency.

### Request signing

After upload limits, routing, caller-authority removal, MCP session mapping and static policy, `Authenticate` sees the prepared method, URL, host, headers and content length. Read `Body` directly or call `GetBody` for a fresh reader and close it. Both work for empty uploads and GET/HEAD verification probes. Caller request trailers are discarded. Never retain the request. Replacing or consuming the reader does not change the forwarded bytes. The transport receives no replay factory.

Apply credential headers and, for HTTP/providers, optional query credentials or signatures. Sign the final values you set. Alloy checks the destination and method after authentication and preserves MCP's exact URL and protected metadata. Failure stops the send. No application rewrite follows signing. Go controls wire framing, header serialization and defaults, connection handling and protocol negotiation; use the URL authority when Host is empty. Compatibility with any particular signing scheme is untested.

### Optional capabilities

Implement only the capabilities the driver needs. All methods must honor cancellation and support concurrent calls.

```go
type LogoutDriver interface {
    Logout(context.Context) error
}
type BearerCredentialSource interface {
    CurrentBearerCredential(context.Context) (string, error)
}
type ResponseObserver interface {
    ObserveResponse(ctx context.Context, status int, challenges []string) error
}
```

- `LogoutDriver` overrides local deletion for explicit managed logout. Failure returns a sanitized error without deleting the record as a fallback.
- `BearerCredentialSource` supplies the complete current Authorization header value, including the Bearer prefix, during HTTP/provider evidence comparison. It must never renew or contact upstreams. Missing capability, read failure or changed credentials make cached results stale.
- `ResponseObserver` applies only to MCP forwarding. Drivers using the former `ObserveResponse(*http.Response) error` signature must adopt the signature above to keep receiving observations. `ObserveResponse` receives the exchange context, final status and a private copy of `WWW-Authenticate` values before filtering and session commitment. Treat challenges as sensitive. Failure produces a generic 502 without replay. Native MCP separately checks initialization results and preserves the response stream. HTTP/provider passive evidence uses status and request identity internally; probes record status only.
