# HTTP services

Import `alloy/service`. Register a fixed HTTP API on a [Go server](server.md#registration-and-grants) and resolve it from a [Go node](node.md#native-connection-resolution). [Provider configurations](providers.md#config) embed the same `HTTP` declaration. [MCP](mcp.md) has its own exact-endpoint configuration.

## HTTP declaration and connection

```go
type HTTP struct {
    BaseURL               string
    Auth                  Auth
    Request               RequestPolicy
    Verify                *Verification
    Timeout               time.Duration
    MaxRequestBytes       int64
    MaxConcurrentRequests int
}
```

- `BaseURL` is the approved upstream root. Use HTTPS or HTTP on a literal loopback IP. User information, queries, fragments and traversal paths are rejected. Omit the port to use the scheme default; an explicit port must be 1 to 65535, and empty suffixes, zero, out-of-range and malformed ports fail registration before any upstream I/O. The same endpoint check applies to provider and [MCP](mcp.md) registrations.
- `Auth` is required. Choose a [declaration or named profile](authentication.md). Use `service.NoAuth{}` explicitly for a public API.
- `Request` and `Verify` are optional. They control nonsecret request changes and a read-only access check.

### Limits

Each registration has independent capacity across its clients, including registrations sharing a profile. Zero selects the default; negative limits fail registration.

- `Timeout`: one minute for the complete exchange, including streamed responses.
- `MaxRequestBytes`: 1 MiB buffered upload. An oversized body returns 413 before authentication.
- `MaxConcurrentRequests`: 32, configurable up to 1024. A full registration returns 503 before reading the upload or applying upstream credentials. Streams hold slots through completion.

### Node connection

```go
func NewConnection(baseURL, token string) Connection
func (c Connection) BaseURL() string
func (c Connection) HTTPClient() *http.Client
```

Grant `server.Client.HTTP` separately from provider and MCP grants. `n.HTTP(ctx, name)` checks access and returns a gateway base URL ending in `/`. `NewConnection` only packages supplied settings.

Use `c.HTTPClient()` to attach the existing Alloy token under that gateway origin and path. It rejects redirects, host overrides and ambiguous paths and disables environment proxies. There is no client-wide timeout. Set request deadlines and close response bodies. `String` and `GoString` redact credentials. See the [registration and request example](../../service/README.md#register-and-use-an-http-api).

## Request policy and verification

```go
type RequestPolicy struct {
    SetHeaders   map[string]string
    StripHeaders []string
    StripQuery   []string
}
```

The gateway removes common caller authority, strips the configured query keys and headers, then sets fixed headers. Authentication runs last. Match query keys by exact name and headers case-insensitively. Use only nonsecret values. Credential, cookie, forwarding, host and transport fields are reserved, including the selected key header. Provider presets can require additional stripping or fixed values that an overlay cannot disable.

### Configure a check

```go
type Verification struct {
    Method string
    Path   string
}
type VerificationResult struct {
    State      string
    CheckedAt  time.Time
    Method     string
    Path       string
    StatusCode int
}
```

Set `Verify: &service.Verification{Path: "models"}` only when that endpoint is a safe read. `Method` defaults to GET; HEAD is the other supported method. `Path` must be relative to `BaseURL`, without a leading slash, traversal, percent escapes, backslashes, query or fragment.

[Server.VerifyAuth](server.md#explicit-authentication) uses the same policy, credential application and destination guard as forwarding. It has a ten-second deadline and a 64 KiB **response header** limit. It rejects redirects and closes the response without reading its body. Successful setup runs configured checks. Candidate managed keys must pass all affected checks before replacement. A failed check cannot undo a saved OAuth refresh.

### Interpret the result

- `verified`: 2xx for the specific operation at the recorded time.
- `rejected` or `forbidden`: 401 or 403 respectively. Normal traffic can also record these outcomes for identifiable credentials.
- `unavailable`: no conclusive response, including network failure or other status.
- `unknown`: configured, with no evidence yet. `unconfigured`: no probe and no cached evidence.
- `stale`: the current credential changed or could not be compared. An opaque driver can opt into [bearer comparison](authentication.md#optional-capabilities).

Evidence lives in the server process, scoped to a resource and effective credential. Inspection never probes or renews. A successful check makes no claim about other operations, spending limits or future access.
