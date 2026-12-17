# Provider integrations

Alloy manages access and server-side authentication without translating inference APIs. A provider registration is a named upstream connection, not a model catalog or an agent harness.

**Implemented scope:** see [server forwarding](../docs/server.md#native-http-gateway-behavior) for request processing and the [provider API reference](../docs/sdk-reference/providers.md) for exact settings/defaults. The native SDK runs on the node, requests/responses pass through the Alloy gateway, and the upstream provider runs the model. Harness execution, interactive credential issuance, and remote helper enrollment are not implemented by these provider helpers; local Codex/OpenCode composition is covered separately in the [harness reference](../docs/sdk-reference/harness.md).

## Shared declarative authentication

Use `WithAuth(service.APIKey{...})` on known providers or `custom.Provider(service.HTTP{...})` for custom native inference endpoints. Authentication methods live under `alloy/service`; vendor adapters supply defaults and policy. The OpenAI adapter also declares Sign in with ChatGPT as `openai.WithSIWC()` over the shared OAuth policy engine. See the [HTTP/auth guide](../service/README.md) for inline declarations, optional named sharing, setup, and verification.

## Package boundaries

The CLI's [JSON-first server definition](../docs/server.md#json-first-server-definition) compiles into the same Go provider constructors. The [gateway adapters](../docs/sdk-reference/providers.md#custom-upstreams-and-gateway-presets) for xAI, OpenRouter, Vercel, OpenCode, Groq, and DeepSeek expose registration and native SDK setup just like the OpenAI, Google, and Anthropic packages. `{"use":"alloy.openai"}` selects a managed OpenAI API key. All providers share declarative setup and can start pending credentials without blocking unrelated capabilities.

- `alloy/provider`: public configuration, connection settings, and authentication helpers. Custom integrations use the common HTTP declaration or a trusted `service.Driver` dependency.
- `alloy/provider/openai`, `alloy/provider/google`, `alloy/provider/anthropic`: optional first-party registration defaults and native SDK setup.
- `alloy/credentials`: public opaque-record storage contract and a namespaced OS-keyring-backed store for custom integrations; see [credential storage](../credentials/README.md).
- `internal/credentialstore`: shared encryption, atomic file I/O, and cross-process locking.
- `internal/http`: shared transports, HTTP authentication, managed keys, and the browser OAuth/OIDC policy engine used by declarative HTTP and provider resources.
- `internal/provider/presets`: shared built-in endpoint/header metadata and OpenAI SIWC declarative OAuth policy values used by public adapters and CLI configuration.
- `internal/http/gateway`: shared fixed-upstream HTTP/provider forwarding; `internal/provider/proxy` retains the provider compatibility boundary. Routes and message contracts are in `internal/wire`; the gateways enforce separate grants.

All providers use the server-managed key lifecycle or an explicit environment source. Inject stores through `server.WithCredentialStore`; use `LoginAuth` and `LogoutAuth` for setup/removal.

## Register Gemini and Anthropic

Provision `GOOGLE_API_KEY` and `ANTHROPIC_API_KEY` in the server's protected environment for the explicit declarations below. To use server-managed keys instead, omit `WithAuth` and use a named server with explicit setup.

```go
import (
    "alloy/provider/anthropic"
    "alloy/provider/google"
    "alloy/server"
    "alloy/service"
)

srv := server.New()

if err := srv.AddProvider("google", google.Provider(google.WithAuth(service.APIKey{Source: service.Environment("GOOGLE_API_KEY")}))); err != nil {
    return err
}

if err := srv.AddProvider("anthropic", anthropic.Provider(anthropic.WithAuth(service.APIKey{Source: service.Environment("ANTHROPIC_API_KEY")}))); err != nil {
    return err
}

if err := srv.AddClient("worker", server.Client{
    Token: protectedAlloyToken,
    Providers: []string{"google", "anthropic"},
}); err != nil {
    return err
}

return srv.Run(ctx)
```

`protectedAlloyToken` is a separate, randomly generated Alloy client credential of at least 32 non-whitespace ASCII characters. It is not either provider's API key.

Registration has no credential-reading or network side effects. `Run` reports local availability warnings without renewing; a real request may still fail because a key is revoked, lacks access, or has no quota. Explicit `LoginAuth` manages setup. Configured verification checks only a documented safe operation, not universal entitlement.

## Use native SDKs on a node

Given an authorized `*node.Node` named `n`, Gemini uses `google.golang.org/genai`:

```go
connection, err := n.Provider(ctx, "google")
if err != nil {
    return err
}

client, err := google.Client(ctx, connection)
if err != nil {
    return err
}

response, err := client.Models.GenerateContent(ctx, model, genai.Text("Hello"), nil)
```

Anthropic uses `github.com/anthropics/anthropic-sdk-go/v2`, imported below as `native`:

```go
connection, err := n.Provider(ctx, "anthropic")
if err != nil {
    return err
}

client := anthropic.Client(connection)
message, err := client.Messages.New(ctx, native.MessageNewParams{
    Model: native.Model(model),
    MaxTokens: 256,
    Messages: []native.MessageParam{
        native.NewUserMessage(native.NewTextBlock("Hello")),
    },
})
```

The application chooses `model` from those available to its upstream account and handles the native result/error. No Alloy model names or normalized response types are introduced. Native HTTP streaming is also supported through `Models.GenerateContentStream` and `Messages.NewStreaming`; no idle node session is required.

## Authentication boundaries and limitations

- Node SDK helpers use the Alloy connection, not ambient API keys, Anthropic profiles/custom headers, or Google Vertex/backend/endpoint defaults.
- Gemini uses the Developer API with an explicit `v1beta` version. Its SDK sends a nonsecret placeholder API key plus the Alloy bearer token to the gateway; the gateway removes both before applying the server's Google key.
- Gemini's server authentication removes caller `key`/`access_token` query credentials and `X-Goog-User-Project` billing selection while preserving other query parameters.
- Anthropic's SDK sends the Alloy bearer token and its normal API-version header; the gateway replaces authentication with the server's `x-api-key`.
- HTTP retries are disabled for the demonstrated Gemini Models and Anthropic Messages methods. Callers still own cancellation, streaming cleanup, and application retry policy. Other native SDK services have not been compatibility-tested.
- This is not Vertex AI, Google ADC/workload identity, Claude subscription OAuth, or a Claude Code/Antigravity harness integration. Gemini Live/WebSocket sessions and resumable upload compatibility are not implemented or promised.
- Existing gateway limits still apply: provider-wide grants, bounded request bodies and stream duration, no protocol upgrades or redirects. See [server structure](../docs/server.md#implemented-provider-connections).

## Custom API-key services

Custom providers do not require an Alloy-maintained package:

```go
// Imports: "alloy/provider/custom", "alloy/service".
return srv.AddProvider("custom", custom.Provider(service.HTTP{
    BaseURL: "https://inference.example.com",
    Auth: service.APIKey{Header: "X-Custom-Key", Source: service.Environment("INFERENCE_API_KEY")},
}))
```

Provision `INFERENCE_API_KEY` in the protected server environment. For standard OAuth use `service.OAuth`; genuinely custom signing/setup uses a trusted `service.Driver` supplied through `server.WithAuthDriver`. No `internal/` imports are required.

Protocol references: [Gemini API keys](https://ai.google.dev/gemini-api/docs/api-key), [Google Gen AI Go SDK](https://github.com/googleapis/go-genai), [Anthropic API overview](https://platform.claude.com/docs/en/api/overview), and [Anthropic Go SDK](https://github.com/anthropics/anthropic-sdk-go).
