# TypeScript node API

**Experimental.** This client covers a subset of Go node operations. Import from the unpublished ESM package `@alloy/sdk`. [Build it locally](../../sdk/typescript/README.md) to consume a Go server from a Web API runtime. The client resolves HTTP services, providers, MCP and harness profiles and exchanges events. Named same-user discovery, persistent handshake sessions and server embedding are Go features. The client does not read CLI bindings.

**Transport requirement:** supply a trusted `fetch`. A runtime or global proxy can receive the Alloy token even when the destination passes SDK validation. Control proxy routing before using real credentials. See [transport setup](../../sdk/typescript/README.md#choose-the-transport-explicitly).

## Node construction and methods

```ts
type Fetch = typeof globalThis.fetch;
interface NodeConfig {
  name: string;
  serverURL: string;
  clientToken: string;
  fetch: Fetch;
}
interface RequestOptions {
  signal?: AbortSignal;
}
```

`new AlloyNode(config)` validates without I/O. Supply an HTTP origin with a literal loopback address or `host.docker.internal` and an explicit port; token is required and must have 32–4096 printable non-whitespace ASCII characters.

### AlloyNode methods

Each method accepts a final optional `RequestOptions` argument. Use `signal` for cancellation.

- `http(name): Promise<HTTPConnection>`
- `provider(name): Promise<ProviderConnection>`
- `mcp(name): Promise<MCPConnection>`
- `publicMCP(name): Promise<MCPConnection>`
- `harnessProfile(name): Promise<HarnessConnection>`
- `publish(subject, payload: JSONValue): Promise<string>`
- `subscribe<T = JSONValue>(name, subject): Promise<Subscription<T>>`

No method issues narrower tokens or runs a harness. Control requests are bounded to five seconds; event operations use fifteen seconds around ten-second polls. No automatic reconnection/replay is supplied. Cancellation/auth/protocol/transport failures are surfaced to the application.

## Native connections and profiles

`HTTPConnection` is a type with readonly `baseURL: string` and `fetch: Fetch`. `node.http(name, options?)` checks the HTTP grant and requires status 204 before yielding a connection with a trailing-slash gateway base URL. Resolution does not contact the upstream. A resource name consists of 1–128 ASCII letters, digits, underscores, hyphens or periods; `.` and `..` are excluded. HTTP and provider grants are independent.

The helper fetch attaches the client's existing Alloy authorization inside this subtree only; HTTP has no token getter. Use absolute URLs, for example `new URL("records/42", connection.baseURL)`. HTTP access rejections are `AlloyError` with status; gateway denials are native `Response` values. Revocation invalidates subsequent use of a resolved connection. Native responses use caller-supplied signals and cleanup.

`ProviderConnection` exposes readonly `baseURL`, `token`, and `fetch`; `MCPConnection` exposes readonly `url`, `token`, and `fetch`. Constructors accept `(endpoint, token, fetcher)` and only package settings; prefer node resolution for access checks. Authenticated fetch is restricted to the provider gateway subtree or exact MCP endpoint, rejects redirects, and strips caller cookies/proxy auth. It has no implicit one-minute native request deadline; callers own cancellation/cleanup. Injected transport still receives the credential and must be trusted.

### Harness settings

`HarnessConnection` contains `profile`, `provider`, and `mcp: ReadonlyMap<string, MCPConnection>`. `HarnessProfile` uses `provider`, `mcp`, and exactly one native options object, `codex` or `opencode`; see the [shared option meanings](harness.md). Lower-camel-case Codex fields and OpenCode `model`/`api` match wire configuration. Serialization/stringification of node/connection instances is redacted; explicit token/config objects are not safe to log.

## Events

```ts
interface Event<T = JSONValue> {
  readonly id: string;
  readonly subject: string;
  readonly producer: string;
  readonly correlationId: string;
  readonly causationId?: string;
  readonly publishedAt: string;
  readonly payload: T;
}
interface EventContext {
  readonly signal: AbortSignal;
  publish(subject: string, payload: JSONValue): Promise<string>;
}
type EventHandler<T = JSONValue> = (
  event: Event<T>,
  context: EventContext,
) => void | Promise<void>;
```

### Subscription lifecycle

`Subscription<T>.run(handler, options?)` returns `Promise<void>`, invokes handlers serially, and cannot run concurrently on one object; it may run again after stopping. Resolving acknowledges, throwing/rejecting fails, and caller cancellation releases with bounded cleanup and returns normally. Context expires two seconds before lease expiry. `context.publish` carries lineage; ordinary `node.publish` does not inherit async-local context.

Delivery shares the [Go contract](node.md#durable-events): at least once, no backfill to newly created subscriptions, five-minute leases, retries after one/two seconds, and third-failure retention. Follow-up publish/input acknowledgment are not atomic. `T` is only a compile-time assertion; validate payloads yourself.

### Payload limits

`JSONValue` comprises JSON null/boolean/number/string/arrays/objects. Encoded payloads are limited to 512 KiB with Go-compatible escaping. Undefined, non-finite numbers, functions, symbols, bigint, and cycles are rejected. Use strings for large exact integers. `publishedAt` retains RFC3339 text; parsing as JavaScript milliseconds loses submillisecond precision.

## Errors and exports

`AlloyError` extends `Error` with `code: ErrorCode` and optional numeric `status`. Codes are `invalid_argument`, `unauthorized`, `forbidden`, `http`, `transport`, `protocol`, `aborted`, and `timeout`. Errors omit response bodies, tokens, underlying causes, and private abort reasons; native SDK calls retain native errors. Completion cleanup is bounded to three seconds/remaining lease time.

The package also exports `Fetch`, `RequestOptions`, `JSONValue`, event types, `CodexOptions`, `OpenCodeOptions`, `HarnessProfile`, and `HarnessConnection`. Exact declarations live in [`src/index.ts`](../../sdk/typescript/src/index.ts) and its re-exported modules; shared fixtures in [`sdk/protocol`](../../sdk/protocol/README.md) check cross-language compatibility, not public wire-version stability.
