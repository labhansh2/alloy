# SDK guide

Alloy lets a program use shared infrastructure while keeping its own language, libraries and execution model. This supports the [vision of a personal system that grows over time](vision.md): a useful program can become part of a larger workflow without moving its code or its credentials into every other program.

Go embedding is the development focus. Use `alloy/server` to configure and run a server and `alloy/node` to consume it. The experimental TypeScript node client exercises the shared protocol from a second language. We maintain interoperability for shared operations without requiring every Go feature in TypeScript. The CLI and `server.json` remain experimental and may lag the Go SDK.

## Two kinds of interaction

Consider a research reviewer that reads notes and asks a model to summarize open questions. It needs the response to each of those calls immediately. A separate program that writes a daily briefing can use the review later, even if the reviewer has already exited.

- **A connection** gives the reviewer a way to call a specific service. The program uses that service's native API, including its streaming behavior and errors. The [server](server.md#shared-http-gateway) enforces access and applies upstream credentials. The client can change models or use new upstream operations without waiting for Alloy to define equivalents.
- **An event** gives the reviewer a way to publish a result without knowing who will handle it. The [broker](server.md#event-coordination-and-storage) records deliveries for existing subscriptions. The programs agree on a subject and payload schema. Adding another subscriber leaves the producer's code and grants unchanged.

The difference matters for failure handling. A failed native call returns to its caller. An accepted event can outlive the publisher, and a consumer may receive it more than once. The application decides which effects are safe to repeat.

## From a registration to a native SDK call

The server names its model connection `writer`. The reviewer depends on that name while the server chooses the upstream endpoint and credentials. This Go server registers the model and grants the reviewer access without a CLI project or `server.json`:

```go
// Imports: "alloy/server" and "alloy/provider/openai".
srv := server.New(server.WithName("research"))
if err := srv.AddProvider("writer", openai.Provider()); err != nil {
    return err
}
if err := srv.AddClient("reviewer", server.Client{
    Token:     protectedAlloyToken,
    Providers: []string{"writer"},
}); err != nil {
    return err
}
return srv.Run(ctx)
```

This example grants the reviewer access only to `writer`. The server can start before setup. To provision the managed key, call `srv.LoginAuth(ctx, service.LoginOptions{}, "provider/writer")` in a separate setup path after registration. Use the same server namespace when you run the server. The client token is a separate random secret of 32–4096 printable, non-whitespace ASCII characters shared with the reviewer. See the [embedding guide](../server/README.md) for setup and listener readiness.

### Go client

The reviewer uses the server's local URL and its Alloy client token. It can create the node once and resolve connections as needed. The following excerpt assumes the caller supplies `ctx`, `serverURL`, `protectedAlloyToken`, a question string `question` and an available model ID `model`.

```go
// Imports: "alloy/node", "alloy/provider/openai",
// openaiSDK "github.com/openai/openai-go/v3", "github.com/openai/openai-go/v3/responses".
n, err := node.New(node.Config{
    Name:        "reviewer",
    ServerURL:   serverURL,
    ClientToken: protectedAlloyToken,
})
if err != nil {
    return err
}
conn, err := n.Provider(ctx, "writer")
if err != nil {
    return err
}
client := openai.Client(conn)
result, err := client.Responses.New(ctx, responses.ResponseNewParams{
    Model: model,
    Input: responses.ResponseNewParamsInputUnion{
        OfString: openaiSDK.String("Summarize this research question: " + question),
    },
})
```

The native client sends the request to Alloy. Alloy rechecks the grant and applies the upstream credential. The program handles the native result and error. A successful resolution means the client has access to the registration; it cannot tell you whether the account has quota or access to the model.

### Go client on the same user account

For trusted local applications, opt into `server.WithAccess(server.SameUser())` alongside `server.WithName("research")` when constructing the server. After readiness, use `node.Config{Name: "reviewer", ServerName: "research"}` instead of a URL and token. The same-user binding grants access to all resources, so an isolated reviewer that should see only `writer` must run without access to that binding and use its scoped token. After a restart, resolve the binding again and recreate your native clients.

### TypeScript client

The experimental `@alloy/sdk` package resolves the same registration. Supply a trusted transport because it receives the client credential. The SDK exposes the settings needed by the native client:

```ts
import { AlloyNode } from "@alloy/sdk";

const node = new AlloyNode({
  name: "reviewer",
  serverURL,
  clientToken: protectedAlloyToken,
  fetch: trustedFetch,
});
const writer = await node.provider("writer");
```

Use `writer.baseURL`, `writer.token` and `writer.fetch` when configuring the provider SDK. The [TypeScript guide](../sdk/typescript/README.md#native-provider-sdks) shows the native call and explains proxy settings.

### Choosing another connection

- **HTTP:** `n.HTTP(ctx, name)` in Go and [`node.http(name, { signal })`](../sdk/typescript/README.md#general-http-services) in TypeScript resolve a base URL and authenticated native client for the named HTTP service. For example, a record lookup uses `connection.fetch(new URL("records/42", connection.baseURL), { signal })` in TypeScript. The server supplies the upstream authentication; changing the registered service behind the lookup needs no SDK update.
- **MCP:** a client with a grant for `notes` can call `n.MCP(ctx, "notes")` and open a native session with `mcp.Connect`. The client owns session cleanup.
- **Harness:** `n.HarnessProfile(ctx, "review")` resolves the native options and all referenced connections together. The embedded example above would need the additional registrations and grants before this call could succeed.

A client that only needs to ask one question can exit when the response arrives. To react to requests from other programs, it can instead run a [durable event handler](node.md#a-research-inbox).

## Composition and authority

A server application chooses the resources and authorization policy. A node asks for a resource by its local name. This separates decisions that change at different rates: the server can rotate a key while the client keeps using the same native SDK. The server checks access again at the gateway so a previously resolved connection cannot bypass revocation.

A harness profile groups native options and resource references. Resolving one must satisfy all its dependencies. Otherwise a profile could become an indirect way to obtain a connection the client could not resolve directly. The program still decides where to run the harness and which files it can reach. See [profile resolution](server.md#harness-options-compose-approved-capabilities).

## Language boundaries

The Go server owns registration, policy, credential coordination and durable delivery. The experimental CLI composes supported registrations from a portable definition. Go applications can supply trusted runtime dependencies such as stores and authentication drivers directly.

Go and TypeScript nodes use the same server for their shared operations, with language-specific cancellation and execution conventions. Named same-user discovery and persistent handshake sessions are available in Go; TypeScript requires explicit connection settings and a trusted fetch. For example, a Go handler can carry event lineage through its context; a TypeScript handler receives an explicit publisher bound to the delivery. [Protocol fixtures](../sdk/protocol/README.md) check interoperability across implementations. The private wire format can evolve independently of application payloads.

The [API reference](sdk-reference/README.md) describes the available surface in each language. For implementation examples, see [Go embedding](../server/README.md), [Go nodes](../node/README.md) and the [experimental TypeScript SDK](../sdk/typescript/README.md).

## Proposed SDK improvements

The implemented API is a working foundation, not a finished authoring experience. Refine connection setup, identity/binding, cancellation, subscription ownership, and optional function wrappers against both small scripts and existing applications. Preserve native resource clients and shared event semantics while keeping each language idiomatic.

### Proposed `Send` and `OnReceive`

These are possible convenience names, not a decided rename: `Send` could publish to a subject, and `OnReceive` could open a durable inbox and run a handler. Keep separate subscription creation available so durable receipt can be established before a consumer runs. Current Go APIs remain `Publish`, `Subscribe`, and `Subscription.Run`; Python/wrapper sketches are not commitments to matching signatures.

### Future Python sketch

**Illustrative only: there is no Python SDK today, and these names/signatures are not a settled API.** A small async client should fit into an existing application's lifecycle rather than require a new application framework:

```python
# Proposed API, not runnable with the current repository.
async def receive_work(alloy_node):
    inbox = await alloy_node.subscribe("research", "research.requested.v1")

    async def handle(event, context):
        # Validate the payload and perform ordinary Python work.
        await context.publish("research.completed.v1", {"request": event.id})

    await inbox.run(handle)
```

Optional wrappers/decorators could simplify registration later. Go, TypeScript, Python, and other clients should share delivery semantics without forcing identical language APIs or classes.
