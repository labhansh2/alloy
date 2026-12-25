# MCP connections

Import `alloy/mcp`. Register a fixed HTTP endpoint or a trusted stdio executable with `srv.AddMCP`, grant its name in `server.Client.MCP`, then resolve it with `n.MCP`. Each grant covers the connection, including future tools added upstream. See the [usage guide](../../mcp/README.md) and [session rules](../server.md#native-mcp-connection-gateway).

## Config

```go
type Config struct {
    URL                   string
    Auth                  service.Auth
    Command               string
    Args                  []string
    Env                   map[string]service.Source
    Cwd                   string
    Timeout               time.Duration
    MaxRequestBytes       int64
    MaxConcurrentRequests int
    MaxSessions           int
    SessionTTL            time.Duration
}
```

Set exactly one of `URL` and `Command`. Mixing transports fails registration. Both expose Streamable HTTP to nodes under the same client grants.

- `URL`: fixed HTTPS or literal-loopback HTTP endpoint, without userinfo/query/fragment. Registration does not host its process or grant access.
- `Auth`: defaults to `mcp.NativeAuthorization{}` for HTTP and is rejected with `Command`. Choose a [mode](#declarative-mcp-authorization) below. A named profile must resolve to a compatible method.
- `Command`: executable resolved at registration with `exec.LookPath`. The resolved path must be absolute. Go embedding only. Stdio registrations have no HTTP auth profile or login step.
- `Args`: passed directly, without a shell. `Cwd` defaults to the server working directory; an explicit path must be absolute. Arguments and paths cannot contain NUL.
- `Env`: child variable names mapped to `service.Environment` references. Both names must match `[a-zA-Z_][a-zA-Z0-9_]*`. Values are read on each launch. Unset sources fail initialization with the child and source variable names. Stdio children receive a minimal baseline: `HOME` from the server user's home directory, `USERPROFILE` there on Windows, and `PATH` made from unique absolute entries in the server's `PATH`. Empty and relative path entries are removed. Explicit bindings override baseline values. Other ambient variables are not copied; Go may supply OS-required variables such as Windows `SYSTEMROOT`. Registration snapshots arguments and bindings. Leave `Args`, `Env` and `Cwd` unset for HTTP.

### Limits

- `Timeout`: entire exchange including SSE; zero selects five minutes.
- `MaxRequestBytes`: buffered upload maximum; zero selects 1 MiB.
- `MaxConcurrentRequests`: includes streams; zero selects 64; values above 1024 fail validation. Excess requests receive 503 independently of session limits.
- `MaxSessions`: mappings across clients; zero selects 1024 for HTTP or 16 for stdio. Sessionless admissions also temporarily reserve capacity.
- `SessionTTL`: lifetime from creation, not idle time; zero selects 30 minutes. Expired sessions return 404 and require native reinitialization.

Negative limits fail validation. Legacy HTTP+SSE, downstream OAuth and browser-origin access are unsupported.

### Stdio lifecycle

A valid authorized `initialize` reserves a child slot and starts one process per session. The bridge supports stateful Streamable HTTP negotiation, one JSON-RPC message per POST and streamed replies. Clients probing `server/discover` must support fallback to `initialize`. No batching or SSE replay. The SDK limits child frames to 16 MiB. Leave enough concurrent exchanges for standalone streams, callbacks and cancellation.

The lifetime starts at launch and is capped by the client credential expiry. DELETE, expiry, revocation, failed initialization and server shutdown initiate cleanup. The bridge closes the pipes, allows 500 ms for exit, then kills an unresponsive child. On Unix it also cleans up the process group. Elsewhere only the direct child is managed. A crash invalidates the session; clients must initialize again. No automatic replay. See [execution trust](../security.md#native-connection-boundaries).

## Connection

```go
func NewConnection(url, token string) Connection
func (c Connection) URL() string
func (c Connection) Token() string
func (c Connection) HTTPClient() *http.Client
func Connect(ctx context.Context, connection Connection) (*native.ClientSession, error)
```

`NewConnection` only packages settings; normal callers use `node.MCP`. URL is the Alloy endpoint and token retains all existing Alloy grants, not upstream credentials. `HTTPClient` injects auth only at that exact endpoint, rejects redirects/environment proxies, and has no client-wide timeout cutting off SSE. Callers own deadlines, reconnection, and stream/session cleanup. `String()`/`GoString()` redact credentials.

`Connect` constructs an ordinary `github.com/modelcontextprotocol/go-sdk/mcp` client/session with native default protocol negotiation, no standalone SSE listener, and no transport retries. Use the session's native tools/resources/prompts methods and close it when finished. For custom client capabilities, identity metadata, protocol selection, or options, construct a native client from the connection settings directly.

## Declarative MCP authorization

- **Negotiate:** omitting HTTP auth in Go or JSON selects `mcp_native`, equivalent to `mcp.NativeAuthorization{}`. In Go, configure `server.WithName` or inject a credential store for `mcp/<name>` to persist the negotiation state.
- **Require OAuth:** `mcp.Authorization{}` selects `mcp_oauth`. Use the [fields below](#upstream-oauth) to configure issuer approval or registration. Generic `service.OAuth` is not accepted for MCP.
- **Supply a key:** use `service.APIKey` with an explicit header. Session, negotiation, method, name, parameter and resumption fields are reserved, including for [named applications](authentication.md#optional-named-sharing-and-adapter-policy).
- **Require no upstream credential:** `service.NoAuth{}` skips negotiation and retains Alloy authorization.
- **Inject trusted Go behavior:** `service.Custom` selects a [driver](authentication.md#trusted-driver-dependency). It must preserve the exact endpoint, method, framing and protected metadata.

### Native negotiation

Status begins `unknown`. While unknown, only a single unambiguous `initialize` object can pass without credentials. A 200 response must contain a JSON-RPC initialize result with the same request ID, a protocol version, capabilities, and server name and version to record public access. Proof must fit in the first 1 MiB of the response and arrive within the exchange timeout. For SSE, Alloy skips comments, empty priming frames, non-message events, and unrelated JSON-RPC notifications. It requires a complete message frame and replays the original bytes, including any read-ahead, to the client.

A mismatched ID, a JSON-RPC error, malformed or ambiguous content, or EOF or size exhaustion before a complete result ends the scan without proving public access. The response still follows ordinary forwarding rules; cancellation ends the exchange without a proof. Two initial probes with valid public results can both succeed against the same public state. A stale observation cannot replace a conflicting stored mode or undo logout on the serving runtime.

An upstream 401 records an OAuth setup requirement, including when a previously public endpoint starts requiring authentication. Subsequent traffic never retries anonymously after OAuth setup or backend failure and never automatically opens a browser. Explicit setup uses the same MCP discovery and issuer policy. Inspection stays local. See the [negotiation boundary](../server.md#explicit-no-auth-upstreams).

### Setup errors

Use `var requirement *mcp.SetupRequirement` followed by `errors.As(err, &requirement)` to distinguish setup guidance.

`requirement.Code()` reports `issuer_approval_required` or `client_registration_required` with static field-level guidance, and `errors.Is(err, service.ErrSetupRequired)` remains true. These errors contain no unapproved issuer URLs, authorization links, response bodies, or secret values. Other upstream/backend failures remain sanitized unavailable errors.

## Upstream OAuth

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

Register inline or use a compatible named declaration. The server supplies a configuration-bound managed store. Each profile binds to the exact MCP resource. Explicit setup can use a caller-supplied browser callback. To replace a registration, use logout and setup; `LoginOptions.Replace` is unsupported.

- `Issuer` explicitly approves an advertised authorization server. Without it, exactly one same-origin issuer is accepted.
- `ResourceMetadataURL` overrides protected-resource discovery on the resource origin.
- `ClientID`/`RedirectURL` must be supplied together for a pre-registered public client. Redirect is fixed `http://127.0.0.1:PORT/oauth/callback`; otherwise dynamic registration retains its allocated callback URL.
- `Scopes` are copied at construction, nonempty and whitespace-free when supplied. Saved incompatible settings fail closed.
- `IntrospectionURL` is an optional approved-issuer-origin public-client endpoint checked during explicit login. Network/protocol failures preserve saved credentials; inactive status allows explicit reauthorization.
- `IdentityFields` are optional token-response string assertions pinned on consent, not verified OIDC subjects.

Construction performs no I/O. Explicit browser setup uses authorization code/S256 PKCE with dynamic or preconfigured public clients. Inspection never refreshes. Requests may refresh under the store lock but never initiate consent or automatically replay operations. Terminal `invalid_grant` requires login; rotated tokens must be saved before use. Explicit nonpositive or over-366-day lifetimes are rejected; omitted expiry is unspecified. See [OAuth lifecycle mechanics](../server.md#upstream-mcp-oauth) and [Notion configuration](../../examples/alpha/README.md#notion-hosted-mcp).
