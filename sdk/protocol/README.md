# SDK interoperability snapshot

`v1.json` records the current HTTP routes, limits and JSON shapes used by the Go and TypeScript node SDKs. `internal/sdkprotocol/fixtures_test.go` marshals real Go wire types and constants and compares them to this file; TypeScript tests consume the same snapshot.

This is an **experimental compatibility snapshot**, not a new server version header, version negotiation mechanism, promise of wire stability, or general public REST API. Applications should use SDK methods rather than construct these routes. A protocol change needs an explicit review of both SDKs and fixtures.

The [HTTP conformance case](http.json) supplies native request data and expected observations to the Go and TypeScript runners. The integration command runs both public clients against the same synthetic registrations. Adding a service behind an existing operation does not extend the snapshot.

## Authentication and connection resolution

- Every operation carries `Authorization: Bearer <alloy client token>`; never an upstream credential. Event requests also carry `X-Alloy-Node` as descriptive metadata. Authentication determines ownership, not that header.
- General HTTP uses `GET /alloy/http/{name}` with no request body. Only 204 resolves to `/alloy/http/{name}/http/` on the configured origin; no upstream I/O or session is needed. Invalid or revoked tokens return 401; an unknown service or missing HTTP grant returns 403. A same-named provider grant is independent.
- Provider and local MCP access checks return 204. The SDK constructs the local gateway URL from the registered connection name. These checks do not establish upstream readiness.
- Public MCP access adds `?public=true`; 204 carries an `Alloy-MCP-Endpoint` HTTPS endpoint. It requires an explicitly configured, ready tunnel. The returned token is the existing client credential, not a narrowed token.
- Harness resolution returns a bounded profile with exactly one `codex` or `opencode` option set. Profile access and all dependencies are independently authorized. Profiles contain resource names/options, not credentials.
- Native provider and MCP responses retain their upstream protocols. SDK connections are settings and authenticated fetch helpers, not new inference/tool APIs. MCP fetch targets the exact endpoint; provider fetch targets only its named gateway subtree. Credentials are deliberately retrievable for native clients and retain all original client grants.
- An HTTP connection exposes an authenticated client/fetch and base URL without a token getter. It targets only its own gateway subtree. The gateway rechecks the grant on every request, forwards the native method, path, query and body under the registered upstream base, and substitutes server-controlled authentication. A denial at the gateway is a native HTTP response (including 401 after revocation); a denial during access resolution is an SDK error. Native bodies and statuses such as 304 remain caller-owned; upstream redirects are rejected by the gateway.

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

SDK errors report a category and optional HTTP status, not upstream bodies, transport causes, tokens or private abort reasons. Unexpected control responses are closed or canceled rather than accumulated. JSON control responses are size-bounded and validated. Native HTTP streaming uses the caller's context (Go) or signal (TypeScript) and cleanup. Go can expose a redirect status on an access check without following it; a Web fetch using `redirect: "error"` can surface the same refusal as a transport error. JavaScript canonicalizes URLs before dispatch; the SDK verifies the canonical origin/path and rejects residual path escapes, while Go validates against its request path representation. A percent escape in a query is not a path escape.

Browser-origin requests are rejected by the existing server; browser support is not implied by use of Web APIs. The TypeScript core requires an explicitly supplied trusted fetch implementation. Redirect rejection and endpoint checks are enforced by the SDK, but proxy configuration/global dispatchers belong to that implementation: Web APIs do not offer the Go client's portable `Proxy: nil` guarantee. Explicitly passing the runtime's global fetch opts into its proxy policy; it does not disable proxies. See the TypeScript package's security notes before deploying it.
