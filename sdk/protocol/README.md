# SDK interoperability snapshot

`v1.json` records the current HTTP routes, limits and JSON shapes used by the Go and TypeScript node SDKs. `internal/sdkprotocol/fixtures_test.go` marshals real Go wire types and constants and compares them to this file; TypeScript tests consume the same snapshot.

This is an **experimental compatibility snapshot**, not a new server version header, version negotiation mechanism, promise of wire stability, or general public REST API. Applications should use SDK methods rather than construct these routes. A protocol change needs an explicit review of both SDKs and fixtures.

## Authentication and connection resolution

- Every operation carries `Authorization: Bearer <alloy client token>`; never an upstream credential. Event requests also carry `X-Alloy-Node` as descriptive metadata. Authentication determines ownership, not that header.
- Provider and local MCP access checks return 204. The SDK constructs the local gateway URL from the registered connection name. These checks do not establish upstream readiness.
- Public MCP access adds `?public=true`; 204 carries an `Alloy-MCP-Endpoint` HTTPS endpoint. It requires an explicitly configured, ready tunnel. The returned token is the existing client credential, not a narrowed token.
- Harness resolution returns a bounded profile with exactly one `codex` or `opencode` option set. Profile access and all dependencies are independently authorized. Profiles contain resource names/options, not credentials.
- Native provider and MCP responses retain their upstream protocols. SDK connections are settings and authenticated fetch helpers, not new inference/tool APIs. MCP fetch targets the exact endpoint; provider fetch targets only its named gateway subtree. Credentials are deliberately retrievable for native clients and retain all original client grants.

## Events

- Publish returns 201 and an event ID only after the event and all matching deliveries commit. JSON payload limit is 512 KiB; the UTF-8 encoding matters, not JavaScript string length. TypeScript matches Go's HTML-safe escaping for `<`, `>`, `&`, U+2028 and U+2029 before measuring to avoid expansion beyond the delivery response bound.
- Subscribe returns 204 and creates/reopens an inbox under the authenticated client. Events before first subscription are not backlog; later events wait while the subscriber is offline. A subscription cannot change its subject.
- Claim returns 200 with `{event, lease, expiresAt}` or 204 after an empty long poll. Poll duration is currently ten seconds; the SDK allows fifteen seconds for the complete exchange. One active five-minute lease per subscription is enforced by the server.
- Finish carries the subscription's `name` and `subject`, lease ID and `ack`, `fail` or `release`; success is 204. A lost/expired lease returns 409 and is eligible for redelivery.
- Handler success acknowledges, exceptions fail, caller cancellation releases. Failures retry after one then two seconds; the third failure remains stored. Handler exceptions and payloads are not sent as error descriptions.
- A handler gets a signal with a deadline two seconds before lease expiry. Completion reporting uses a separate signal, bounded by the remaining lease and three seconds. Handlers must cooperate with cancellation. There is no heartbeat or forced termination of arbitrary application code.
- `EventContext.publish` preserves the current event's correlation ID and uses its ID as causation, on the same node. It is explicit context propagation, not runtime-specific async-local storage. Publishing and acknowledging remain separate operations.
- Events are at-least-once; no client-side operation is automatically retried after a transport failure because the server may already have committed it. No schema registry, idempotency/outbox, retention policy or worker supervisor is added by this SDK.

## Error and transport boundaries

SDK errors report a category and optional HTTP status, not upstream bodies, transport causes, tokens or private abort reasons. Non-success responses are canceled rather than accumulated. JSON control responses are size-bounded and validated. Streaming native responses remain caller-owned and use the caller's signal; no implicit total client timeout truncates MCP SSE.

Browser-origin requests are rejected by the existing server; browser support is not implied by use of Web APIs. The TypeScript core requires an explicitly supplied trusted fetch implementation. Redirect rejection and endpoint checks are enforced by the SDK, but proxy configuration/global dispatchers belong to that implementation: Web APIs do not offer the Go client's portable `Proxy: nil` guarantee. Explicitly passing the runtime's global fetch opts into its proxy policy; it does not disable proxies. See the TypeScript package's security notes before deploying it.
