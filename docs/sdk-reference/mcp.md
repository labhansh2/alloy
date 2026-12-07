# Package `mcp`

Import `alloy/mcp`. Describes native Streamable HTTP connections and upstream OAuth, not an Alloy tool-call API. See [MCP examples](../../mcp/README.md) and [server forwarding](../server.md#native-mcp-connection-gateway).

## Config

```go
type Config struct {
    URL                   string
    Authentication        service.Auth
    Auth                  func(*http.Request) error
    CheckAuth             func(context.Context) error
    Login                 func(context.Context, LoginOptions) error
    Timeout               time.Duration
    MaxRequestBytes       int64
    MaxConcurrentRequests int
    MaxSessions           int
    SessionTTL            time.Duration
}
type LoginOptions struct { Method string }
```

- `URL`: fixed HTTPS or literal-loopback HTTP endpoint, without userinfo/query/fragment. Registration does not host its process or grant access.
- `Authentication`: shared API-key, named-reference, no-auth, trusted custom, or MCP authorization declaration. Mutually exclusive with legacy `Auth`, `CheckAuth`, and `Login`; generic `service.OAuth` is not MCP authorization.
- `Auth`: required concurrent-safe callback on the legacy path; an explicit no-op is appropriate only for an intentionally unauthenticated upstream.
- `CheckAuth`/`Login`: optional startup check and explicit setup callback. `Method` is integration-specific.
- `Timeout`: entire exchange including SSE; zero selects five minutes.
- `MaxRequestBytes`: buffered upload maximum; zero selects 1 MiB.
- `MaxConcurrentRequests`: includes streams; zero selects 64, excess receives 503.
- `MaxSessions`: mappings across clients; zero selects 1024. Sessionless admissions also temporarily reserve capacity.
- `SessionTTL`: lifetime from creation, not idle time; zero selects 30 minutes. Expired sessions return 404 and require native reinitialization.

Negative limits fail validation. Grants cover the whole connection, not individual tools. Streamable HTTP JSON/SSE is supported; stdio bridging, legacy HTTP+SSE, downstream OAuth, and browser-origin access are not.

## Connection

```go
func NewConnection(url, token string) Connection
func (c Connection) URL() string
func (c Connection) Token() string
func (c Connection) HTTPClient() *http.Client
func Connect(ctx context.Context, connection Connection) (*native.ClientSession, error)
```

`NewConnection` only packages settings; normal callers use `node.MCP`/`PublicMCP`. URL is the Alloy endpoint and token retains all existing Alloy grants, not upstream credentials. `HTTPClient` injects auth only at that exact endpoint, rejects redirects/environment proxies, and has no client-wide timeout cutting off SSE. Callers own deadlines, reconnection, and stream/session cleanup. `String()`/`GoString()` redact credentials.

`Connect` constructs an ordinary `github.com/modelcontextprotocol/go-sdk/mcp` client/session with native default protocol negotiation, no standalone SSE listener, and no transport retries. Use the session's native tools/resources/prompts methods and close it when finished. For custom client capabilities, identity metadata, protocol selection, or options, construct a native client from the connection settings directly.

## Declarative MCP authorization

```go
type Authorization struct {
    Issuer              string
    ResourceMetadataURL string
    ClientID            string
    RedirectURL         string
    Scopes              []string
    IntrospectionURL    string
    IdentityFields      []string
}
```

Use `Authorization` as inline `Config.Authentication` or a named auth declaration. `AuthMethod` returns `mcp_oauth`. The server supplies the endpoint and configuration-bound managed store; the fields retain the discovery/client/scope meanings below. Named sharing requires the same exact resource/configuration, never an inferred REST/MCP token exchange. New registrations can start pending login, and `AuthStatus` never refreshes. Explicit setup rejects `service.LoginOptions.Replace` (use logout/setup), but supports a caller-owned browser callback without logging the consent URL. Browser consent retains the existing record-lock lifecycle.

`NativeAuthorization{}` (`AuthMethod: mcp_native`) opts into URL-first negotiation; it does not change zero-value `Config.Authentication`. Status begins `unknown`, and only one unambiguous initialize object may be sent without credentials. A matching native JSON/SSE initialize result records public access; 401 records an OAuth setup requirement. Subsequent traffic never retries anonymously after OAuth setup/backend failure or automatically opens a browser. Explicit setup uses the same MCP discovery/issuer policy. Public-to-401 transitions require setup; inspection stays local. See the [negotiation boundary](../server.md#explicit-no-auth-upstreams).

Explicit setup may return `*SetupRequirement` through `errors.As`; `Code()` reports `issuer_approval_required` or `client_registration_required` with static field-level guidance, and `errors.Is(err, service.ErrSetupRequired)` remains true. These errors contain no unapproved issuer URLs, authorization links, response bodies, or secret values. Other upstream/backend failures remain sanitized unavailable errors.

## Upstream OAuth

```go
func OAuth(config OAuthConfig) (Config, error)
type OAuthConfig struct {
    URL                 string
    Store               credentials.Store
    Issuer              string
    ResourceMetadataURL string
    ClientID            string
    RedirectURL         string
    Scopes              []string
    TokenEnv            string
    IntrospectionURL    string
    IdentityFields      []string
}
```

- `URL` and `Store` are required. Use a separate locked record per resource/account; OAuth chooses no backend.
- `Issuer` explicitly approves an advertised authorization server. Without it, exactly one same-origin issuer is accepted.
- `ResourceMetadataURL` overrides protected-resource discovery on the resource origin.
- `ClientID`/`RedirectURL` must be supplied together for a pre-registered public client. Redirect is fixed `http://127.0.0.1:PORT/oauth/callback`; otherwise dynamic registration retains its allocated callback URL.
- `Scopes` are copied at construction, nonempty and whitespace-free when supplied. Saved incompatible settings fail closed.
- `TokenEnv` is an optional first-choice server-only bearer override; invalid input fails rather than falling back. Explicit setup does not remotely verify this override.
- `IntrospectionURL` is an optional approved-issuer-origin public-client endpoint checked during explicit login. Network/protocol failures preserve saved credentials; inactive status allows explicit reauthorization.
- `IdentityFields` are optional token-response string assertions pinned on consent, not verified OIDC subjects.

Construction performs no I/O. Explicit browser setup uses authorization code/S256 PKCE with dynamic or preconfigured public clients. Normal checks/requests may refresh under the store lock but never initiate consent or automatically replay operations. Terminal `invalid_grant` requires login; rotated tokens must be saved before use. Explicit nonpositive or over-366-day lifetimes are rejected; omitted expiry is unspecified. See [OAuth lifecycle mechanics](../server.md#upstream-mcp-oauth) and [Notion configuration](../../examples/alpha/README.md#notion-hosted-mcp).
