# SDK design

Alloy lets a program use shared infrastructure while keeping its own language, libraries and execution model. This supports the [vision of a personal system that grows over time](vision.md): a useful program can become part of a larger workflow without moving its code or its credentials into every other program.

## Two kinds of interaction

Consider an inbox reviewer that reads mail and asks a model to identify follow-up work. It needs the response to each of those calls immediately. A separate program that writes a daily briefing can use the review later, even if the reviewer has already exited.

- **A connection** gives the reviewer a way to call a specific service. The program uses that service's native API, including its streaming behavior and errors. The [server](server.md#shared-http-gateway) enforces access and applies upstream credentials. The client can change models or use new upstream operations without waiting for Alloy to define equivalents.
- **An event** gives the reviewer a way to publish a result without knowing who will handle it. The [broker](server.md#event-coordination-and-storage) records deliveries for existing subscriptions. The programs agree on a subject and payload schema. Adding another subscriber leaves the producer's code and grants unchanged.

The difference matters for failure handling. A failed native call returns to its caller. An accepted event can outlive the publisher, and a consumer may receive it more than once. The application decides which effects are safe to repeat.

## Composition and authority

A server application chooses the resources and authorization policy. A node asks for a resource by its local name. This separates decisions that change at different rates: the server can rotate a key while the client keeps using the same native SDK. The server checks access again at the gateway so a previously resolved connection cannot bypass revocation.

A harness profile groups native options and resource references. Resolving one must satisfy all its dependencies. Otherwise a profile could become an indirect way to obtain a connection the client could not resolve directly. The program still decides where to run the harness and which files it can reach. See [profile resolution](server.md#harness-options-compose-approved-capabilities).

## Language boundaries

The Go server owns registration, policy, credential coordination and durable delivery. The CLI composes those same registrations from a portable definition. Go embedding also admits trusted runtime dependencies such as stores and authentication drivers, which cannot be serialized into a definition.

Go and TypeScript nodes share the server's semantics while using their own cancellation and execution conventions. For example, a Go handler can carry event lineage through its context; a TypeScript handler receives an explicit publisher bound to the delivery. [Protocol fixtures](../sdk/protocol/README.md) check interoperability across implementations. The private wire format can evolve independently of application payloads.

The [API reference](sdk-reference/README.md) describes the available surface in each language. For implementation examples, see [Go embedding](../server/README.md), [Go nodes](../node/README.md) and the [experimental TypeScript SDK](../sdk/typescript/README.md).
