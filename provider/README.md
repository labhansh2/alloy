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

The helpers disable SDK retries. For streaming, use `Chat.Completions.NewStreaming`, `Messages.NewStreaming` or `Models.GenerateContentStream` respectively. The caller owns cancellation, cleanup and retry decisions. [Gateway limits](../docs/server.md#shared-http-gateway) apply for the whole stream.

The helpers configure the Alloy endpoint and credential. The gateway removes caller authority and applies the selected upstream method. For example, the Google helper supplies a nonsecret API-key placeholder alongside the Alloy bearer token. The gateway strips both and removes caller billing selection. For Anthropic, the gateway preserves the API version and applies the managed key in `X-Api-Key`.

These examples cover HTTP inference. Check the [SDK-specific settings](../docs/sdk-reference/providers.md#native-client-helpers) before using other APIs. A connection does not imply access to a subscription, a harness, resumable uploads or WebSocket sessions.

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
