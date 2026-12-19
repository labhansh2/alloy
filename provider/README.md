# Provider integrations

A provider connects a native inference SDK to an upstream through Alloy. The server holds the upstream credentials. The node chooses a model and sends native requests through the gateway. Pick a [preset](../docs/sdk-reference/providers.md#provider-presets) by endpoint and SDK, or [register a custom endpoint](#custom-api-key-services).

## Register providers and grant access

The example gives one worker access to three resources, one for each [native Go SDK](../docs/sdk-reference/providers.md#native-client-helpers). Register only the resources you need. The resource names are local choices; use them consistently in grants and node calls.

```go
// Imports: "alloy/server", "alloy/provider/openrouter",
// "alloy/provider/anthropic", "alloy/provider/google".
srv := server.New(server.WithName("research"))

if err := srv.AddProvider("router", openrouter.Provider()); err != nil {
    return err
}
if err := srv.AddProvider("claude", anthropic.Provider()); err != nil {
    return err
}
if err := srv.AddProvider("gemini", google.Provider()); err != nil {
    return err
}

if err := srv.AddClient("worker", server.Client{
    Token:     protectedAlloyToken,
    Providers: []string{"router", "claude", "gemini"},
}); err != nil {
    return err
}
return srv.Run(ctx)
```

Generate a separate [Alloy client token](../docs/sdk-reference/server.md#client-permissions) for the worker. Each provider grant covers the whole registration. Registering a provider or sharing its authentication profile never grants access by itself.

## Set up upstream credentials

Every preset defaults to a managed API key. The example uses the `research` credential namespace. Registration is offline and the server can start with keys pending. In an explicit setup path, call `srv.LoginAuth(ctx, service.LoginOptions{})` after registration to set up all three, or pass a selector such as `"provider/router"` to set up one. Startup inspects availability; ordinary requests never prompt.

To read a key from the server environment, replace the corresponding constructor above. For example:

```go
// Additional import: "alloy/service".
config := openrouter.Provider(openrouter.WithAuth(service.APIKey{
    Source: service.Environment("OPENROUTER_API_KEY"),
}))
```

Pass `config` to `srv.AddProvider("router", config)`. The preset still supplies its endpoint, key header and request policy. See [shared profiles and verification](../service/README.md) for setup across resources and [Sign in with ChatGPT](../docs/sdk-reference/providers.md#sign-in-with-chatgpt) for OpenAI plan access.

### Sign in with ChatGPT

For [Sign in with ChatGPT plan usage](https://developers.openai.com/siwc/token-sharing-open-source), select the declarative policy:

```go
// Imports: "alloy/server", "alloy/provider/openai", "alloy/service".
srv := server.New(server.WithName("my-server"))
err := srv.AddProvider("openai", openai.Provider(openai.WithSIWC()))
if err != nil {
    return err
}
return srv.LoginAuth(ctx, service.LoginOptions{}, "provider/openai")
```

Use an eligible model and a streaming Responses request with `store: false`. See [operation restrictions](../docs/sdk-reference/providers.md#sign-in-with-chatgpt) and the [CLI example](../examples/cli-auth-smoke/README.md).

## Use native SDKs on a node

Choose the example matching your preset's SDK. Each assumes an authorized Go node `n`, a caller context `ctx` and a `model` string supported by the upstream account. Handle the returned native response and error. No handshake session is required.

### OpenAI SDK

Use the adapter that matches the registration. This example uses OpenRouter with Chat Completions. Check which operations the upstream supports before choosing Chat Completions or Responses.

```go
// Imports: "alloy/provider/openrouter", native "github.com/openai/openai-go/v3".
connection, err := n.Provider(ctx, "router")
if err != nil {
    return err
}
client := openrouter.Client(connection)
response, err := client.Chat.Completions.New(ctx, native.ChatCompletionNewParams{
    Model: native.ChatModel(model),
    Messages: []native.ChatCompletionMessageParamUnion{
        native.UserMessage("Hello"),
    },
})
```

### Anthropic SDK

```go
// Imports: "alloy/provider/anthropic", native "github.com/anthropics/anthropic-sdk-go/v2".
connection, err := n.Provider(ctx, "claude")
if err != nil {
    return err
}
client := anthropic.Client(connection)
response, err := client.Messages.New(ctx, native.MessageNewParams{
    Model: native.Model(model),
    MaxTokens: 256,
    Messages: []native.MessageParam{
        native.NewUserMessage(native.NewTextBlock("Hello")),
    },
})
```

### Google Gen AI SDK

```go
// Imports: "alloy/provider/google", "google.golang.org/genai".
connection, err := n.Provider(ctx, "gemini")
if err != nil {
    return err
}
client, err := google.Client(ctx, connection)
if err != nil {
    return err
}
response, err := client.Models.GenerateContent(ctx, model, genai.Text("Hello"), nil)
```

## Streaming and authentication boundaries

The helpers disable SDK retries. For streaming, use `Chat.Completions.NewStreaming`, `Messages.NewStreaming` or `Models.GenerateContentStream` respectively. The provider client has no total timeout. Use a caller context to cancel a stream, close it when done, and decide when to retry. [Gateway limits](../docs/server.md#shared-http-gateway) apply for the whole stream.

The helpers use `connection.HTTPClient()`, which adds the Alloy bearer only to requests under that connection's gateway URL. Use the same client for a custom HTTP call; no authentication header is needed. For example, if an OpenAI-compatible resource supports model listing:

```go
// Additional import: "net/http". Use the router connection from above.
request, err := http.NewRequestWithContext(ctx, http.MethodGet, connection.BaseURL()+"models", nil)
if err != nil {
    return err
}
response, err := connection.HTTPClient().Do(request)
if err != nil {
    return err
}
defer response.Body.Close()
```

The SDK credential placeholder is removed before transmission. The Alloy server removes the Alloy bearer before applying the registered upstream authentication. For Anthropic, that preserves the SDK's API-version header and applies the managed key in `X-Api-Key`. Google also strips caller billing selection.

These examples cover HTTP inference. Check the [SDK-specific settings](../docs/sdk-reference/providers.md#native-client-helpers) before using other APIs. A connection does not imply access to a subscription, a harness, resumable uploads or WebSocket sessions.

## Custom API-key services

For a fixed inference endpoint, import `alloy/provider/custom`, `alloy/service` and `time`. The following examples configure the same resource. Substitute your upstream URL, supported header and setup page.

With a server configured for managed credentials:

```go
err := srv.AddProvider("internal-inference", custom.Provider(service.HTTP{
    BaseURL: "https://inference.example.com/v1",
    Auth: service.APIKey{Header: "Authorization", SetupURL: "https://inference.example.com/keys"},
    Timeout: 30 * time.Second,
    MaxRequestBytes: 1 << 20,
    MaxConcurrentRequests: 16,
}))
```

In `server.json`, place this resource under `resources.internal-inference`. Omit `adapter` and `use`:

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

For an environment key, set `Source: service.Environment("INFERENCE_API_KEY")` in the Go key declaration. For OAuth or custom signing, see the [authentication guide](../service/README.md#generic-oauth-without-custom-code). Choose a native SDK compatible with the endpoint.
