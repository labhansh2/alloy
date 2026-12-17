# Native HTTP connections and shared authentication

`alloy/service` describes fixed-upstream HTTP connections and authentication. Inline auth is the ordinary Go embedding API; named profiles are optional explicit sharing. These are implemented Go declarations, **not a JSON loader or general server schema**.

This guide owns examples. Exact types/defaults live in the [service API reference](../docs/sdk-reference/service.md), server setup methods in the [server reference](../docs/sdk-reference/server.md#explicit-authentication), and forwarding/renewal mechanics in [Servers](../docs/server.md#common-service-and-setup-lifecycle).

For a small server declaring real HTTP, AgentMail/Notion/local MCP, and provider connections, use the [native connections example](../examples/native-connections/README.md). Three ordinary nodes consume overlapping connections through native clients under independent grants; upstream credentials are configured once through Alloy's explicit setup.

## Register and use an HTTP API

Server-side imports: `alloy/server`, `alloy/service`, and `time`. Error handling is omitted here for brevity; registration errors must be checked.

```go
srv := server.New(server.WithName("teralith"))

err := srv.AddHTTP("deployment-control", service.HTTP{
    BaseURL: "https://deployments.example.com/v1",
    Auth: service.APIKey{
        Header:   "X-API-Key",
        Source:   service.Managed(),
        SetupURL: "https://deployments.example.com/settings/service-accounts",
    },
    Timeout: 30 * time.Second,
})
```

The deployment API is illustrative, not a built-in integration. `server.WithName` selects a stable encrypted-credential namespace, not a remote identity. Construction and registration do not read credentials, open browsers, or contact upstreams. An omitted API-key source selects managed storage; no environment fallback occurs. Generic HTTP requires an explicit header; `"Authorization"` means bearer application. For an explicit environment reference, use `service.Environment("DEPLOYMENT_API_KEY")`. For an intentionally public API, use `service.NoAuth{}`; missing auth is an error.

Grant node access separately:

```go
err = srv.AddClient("release-monitor", server.Client{
    Token: nodeToken, // protected random Alloy credential, not an upstream key
    HTTP:  []string{"deployment-control"},
})
```

On a Go node, use ordinary `net/http`:

```go
conn, err := n.HTTP(ctx, "deployment-control")
if err != nil {
    return err
}
req, err := http.NewRequestWithContext(ctx, http.MethodGet,
    conn.BaseURL()+"rollouts?environment=production", nil)
if err != nil {
    return err
}
resp, err := conn.HTTPClient().Do(req)
if err != nil {
    return err
}
defer resp.Body.Close()
```

The returned base URL ends in `/` and points to Alloy's gateway. The client attaches Alloy authority only below that origin/path; it rejects redirects, ambiguous paths, and overridden hosts, and does not use environment proxies. Compatible native SDKs can use the same base URL/client. Upstream credentials stay on the server; previously resolved connections do not bypass grant expiry/revocation. HTTP, provider, and MCP grants are independent, even when names or auth profiles match.

The shared HTTP gateway preserves supported native bodies, queries, statuses, and streams without an Alloy request DSL. Admission is connection-wide, not per-operation authorization; generic HTTP does not infer service-specific query credential or billing policy. See [forwarding restrictions](../docs/server.md#native-http-gateway-behavior) and [exact limits](../docs/sdk-reference/service.md#http-declaration-and-connection).

## Explicit setup and inspection

```go
err = srv.LoginAuth(ctx, service.LoginOptions{}, "http/deployment-control")
status, err := srv.AuthStatus(ctx, "http/deployment-control")
```

Setup is explicit and reuses valid credentials. A key-creation URL guides the user; it does not issue a key. Environment-source setup checks its declared variable rather than saving a managed credential. Applications may supply protected-input/browser callbacks through `service.LoginOptions`, not inline secrets or command arguments. See the [server reference](../docs/sdk-reference/server.md#explicit-authentication) for selectors, deduplication, replacement, and errors.

Inspection reports local availability without discovery, refresh, or remote entitlement checks. A declarative server can start pending login; setup can run alongside it without restarting unrelated capabilities. Ordinary traffic never prompts or opens browsers. See [renewal and availability](../docs/server.md#alloy-owned-renewal-and-availability) and the [status/error contract](../docs/sdk-reference/service.md#setup-status-and-errors).

Use `LogoutAuth` for local removal, not upstream revocation. Its result identifies affected consumers of a shared profile; in-flight authority cannot be recalled.

## Optional named sharing

```go
err = srv.AddAuth("deployment-work", service.APIKey{
    Source:   service.Managed(),
    SetupURL: "https://deployments.example.com/settings/service-accounts",
})
err = srv.AddHTTP("rollout-health", service.HTTP{
    BaseURL: "https://deployments.example.com/v1",
    Auth: service.Use("deployment-work", service.Header("X-API-Key")),
})
```

Profiles must be declared before consumers. Sharing is deliberate and conservative, not inferred from an account/vendor name, and confers no grants. See [profile compatibility and record binding](../docs/sdk-reference/service.md#optional-named-sharing-and-adapter-policy) before sharing REST/MCP authority or changing resource identities.

## Provider and MCP adapters

```go
err = srv.AddProvider("openai", openai.Provider(
    openai.WithAuth(service.APIKey{Source: service.Managed()}),
))

err = srv.AddProvider("internal-inference", custom.Provider(service.HTTP{
    BaseURL: "https://inference.example.com/v1",
    Auth: service.APIKey{
        Header: "Authorization",
        Source: service.Environment("INFERENCE_API_KEY"),
    },
}))

err = srv.AddMCP("notion", mcp.Config{
    URL: "https://mcp.notion.com/mcp",
    Auth: mcp.Authorization{},
})
```

Imports are `alloy/provider/openai`, `alloy/provider/custom`, and `alloy/mcp`. Anthropic and Google also offer `WithAuth`; adapters supply API-key header/setup defaults without excluding explicitly configured standard OAuth. Google's query-key/billing sanitization remains intact. Custom providers accept the same HTTP declaration, policy, verification, and limits without becoming a model router.

MCP accepts common auth through `Auth`; MCP OAuth uses `mcp.Authorization`, **not** generic `service.OAuth`. `mcp.NativeAuthorization{}` enables protocol-native negotiation without treating missing credentials as anonymous fallback. Resource discovery, issuer approval, registration, and sessions remain MCP-owned. See [MCP declaration limits](../docs/sdk-reference/mcp.md#declarative-mcp-authorization), including explicit logout/setup for replacement and caller-owned browser callbacks.

Vendor `Provider()` constructors default to shared managed API-key declarations, with explicit environment selection through `WithAuth`. Callback registrations and standalone vendor setup APIs are removed; existing credential files are not imported or deleted. Use `LoginAuth`, `AuthStatus`, and `LogoutAuth` consistently. HTTP/provider declarations optionally support bounded nonsecret request policy and safe upstream verification; see the [reference](../docs/sdk-reference/service.md#request-policy-and-verification). Inspection never probes.

## Generic OAuth without custom code

```go
auth := service.OAuth{
    Source:      service.Managed(),
    Issuer:      "https://identity.example.com",
    ClientID:    "registered-deployment-client",
    RedirectURL: "http://127.0.0.1:9876/callback",
    Scopes:      []string{"deployments.read"},
    Resource:    "https://deployments.example.com",
}
```

Use it as inline `Auth` or a named declaration for a service supporting registered public-client authorization code with S256 PKCE. Optional `service.OAuthPolicy` enables shared engine capabilities such as server-issued dynamic registration, host/ID-token binding, required scopes, bounded/rotating tokens, request restrictions, and registration-retaining logout. Selecting OAuth does not make an API support it. See the [supported fields and restrictions](../docs/sdk-reference/service.md#built-in-authentication) and [lifecycle mechanics](../docs/server.md#unknown-services-and-generic-oauth). The OpenAI preset defaults to an API key and offers a separate [Sign in with ChatGPT option](../docs/sdk-reference/providers.md#openai) declared through this same OAuth policy engine.

## Trusted Go dependencies

`server.WithCredentialStore(id, store)` injects the existing [locked store contract](../credentials/README.md) instead of the default backend. It is a Go runtime dependency, not serializable configuration. Use a separate store record per selected ID/account; sharing a backend object does not establish compatible authority.

For proprietary exchanges/signing, declare `service.Custom{Driver: "company"}` and inject `server.WithAuthDriver("company", factory)`. The [driver contract](../docs/sdk-reference/service.md#trusted-driver-dependency) covers setup, inspection, request authentication, and renewal ownership—not just a request callback. Drivers are trusted Go application code, not sandboxed plugins.

Built-in declarations carry data/references, not callbacks, stores, or live clients. The CLI's [JSON definition compiler](../docs/server.md#json-first-server-definition) resolves built-ins into the same APIs, without accepting executable/custom-driver bindings. Executable extensions, background renewal scheduling, TypeScript HTTP resolution, and remote provisioning remain future work. Old private CLI configurations are rejected rather than migrated.
