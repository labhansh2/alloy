# Alloy TypeScript node SDK

An **experimental, unpublished** ESM client for consuming a Go Alloy server. We maintain this client alongside Go to check [shared protocol behavior](../protocol/README.md) across languages. Server embedding stays in Go. It has no runtime dependencies or Node/Bun/Deno imports. The core uses Web `Request`/`Response`, `URL`, `Headers`, streams, `TextEncoder`/`TextDecoder`, timers and `AbortSignal.any`. Runtime-specific filesystem discovery, CLI bindings and harness/process execution are not part of this package.

Implemented: HTTP, provider and MCP (local and public) connection resolution, harness profiles, durable event publishing and subscription handlers. Construction performs no network/filesystem I/O and starts no background session or process. No server implementation, login flow, grants/credential issuance, automatic retries/reconnection or browser access is added.

Start a server with the [Go SDK](../../server/README.md) and supply the client with an explicit URL and scoped token. Same-user discovery by server name is a Go node feature. The experimental CLI can also compose supported resources from [`server.json`](../../docs/server.md#experimental-cli-server-definition); the TypeScript package does not author or configure servers.

## Build and use locally

From the repository root:

```sh
pnpm install --frozen-lockfile
pnpm sdk:build
```

The package emits JavaScript and declarations into `sdk/typescript/dist/`. In another project, add this local directory as a file dependency after building it (for example `pnpm add file:/absolute/path/to/alloy/sdk/typescript`), then import from `@alloy/sdk`. This package name is a local manifest identifier, not a claim that an npm release or namespace exists. Direct repository examples import the compiled entry point by relative path.

```ts
import { AlloyNode } from "@alloy/sdk";

const node = new AlloyNode({
  name: "research-worker",
  serverURL: "http://127.0.0.1:PORT", // replace PORT with the server's explicit port
  clientToken: protectedAlloyToken,
  fetch: trustedFetch,
});
```

Configure the Go server with `AddHTTP`, `AddProvider`, `AddMCP` or `AddHarnessProfile` and use `AddClient` to grant access separately. `clientToken` is an Alloy credential, not a provider key; supply 32–4096 printable non-whitespace ASCII characters. Generate tokens randomly, use distinct tokens per client/server and provision them through protected configuration; the SDK does not issue them. Display names are not identity. URLs must use a literal loopback IP and explicit port, or the exact `host.docker.internal` container exception. Remote IPs, `localhost`, user credentials, paths, queries and fragments are rejected.

### Choose the transport explicitly

`fetch` is required: it is a **trusted dependency that receives Alloy authority**. It must honor `redirect: "error"`, `credentials: "omit"`, request cancellation and streaming semantics. With a verified, controlled runtime network configuration, this can be `globalThis.fetch.bind(globalThis)`. That choice opts into the runtime's networking policy; it is not a promise of direct routing.

Standard Web APIs cannot portably disable runtime/global proxies. In the disposable proxy test, Node 22.23.3 global fetch ignored the supplied environment proxy; Bun 1.4.5 and Deno 2.9.6 used it, exposing the **fixture-only** bearer token to that test proxy. Never assume loopback addresses are excluded. Clear/verify runtime proxy configuration or supply a transport configured for direct connections before using real credentials. Native SDK global dispatchers and modified fetch implementations also belong to the caller's trust boundary. Go's `Proxy: nil` guarantee is **not** provided by this core.

The SDK restricts authenticated native fetches to the selected gateway, rejects redirects, strips caller cookies/proxy authorization and sets Alloy bearer authorization. These checks cannot stop a malicious or misconfigured injected transport from copying credentials elsewhere. Config objects and explicit `.token` getter results are sensitive even though SDK instance JSON/string output is redacted. Native client retries are configured separately; disable them for mutating/non-idempotent calls unless the application has a safe retry policy.

## General HTTP services

Register an upstream with [`AddHTTP`](../../service/README.md) and list its name in the worker's `server.Client.HTTP` grants. Give the TypeScript worker the name, not the upstream address or credentials. For example, if the `inventory` service exposes `GET records/42`:

```ts
const records = await node.http("inventory", { signal });
const response = await records.fetch(new URL("records/42", records.baseURL), {
  signal,
});
if (!response.ok) {
  await response.body?.cancel();
  throw new Error(`inventory: HTTP ${response.status}`);
}
const record = await response.json();
```

`HTTPConnection` gives you `baseURL` and an authenticated `fetch` with no raw token getter. Use a relative path without a leading slash so it stays under the gateway base. Resolution checks the grant without making an upstream request; HTTP and provider grants are separate even when names match. The server checks every native request again: resolution failures throw `AlloyError`, while a request through a previously resolved connection can return a native 401 after revocation. The caller handles native statuses and owns the response body, cancellation and retries.

The same SDK works with another HTTP registration by changing the supplied service name and configuring its upstream auth and client grant in Go. To use this in an event worker, pass `context.signal` to resolution and fetch, then send the record with `context.publish` to preserve lineage.

## Native provider SDKs

```ts
import OpenAI from "openai";

const connection = await node.provider("openai", { signal });
const openai = new OpenAI({
  baseURL: connection.baseURL,
  apiKey: connection.token,
  fetch: connection.fetch,
  organization: null,
  project: null,
  maxRetries: 0,
});
```

All provider requests still traverse the Go gateway; upstream authentication credentials remain server-side. Native response bodies are not secret-scrubbed if an upstream itself returns sensitive content. `.token` retains **all** the client's existing Alloy grants, not narrowed provider authority. Native request/response APIs, account entitlements, gateway size/time limits and provider-wide grants remain unchanged. The helper fetch accepts only the named provider gateway subtree; it does not allow cross-origin credential forwarding. Native streaming calls have caller-owned deadlines and cleanup; unlike the Go provider `HTTPClient`, there is no implicit one-minute TypeScript client deadline.

## Native MCP SDKs and profiles

```ts
import { Client } from "@modelcontextprotocol/sdk/client/index.js";
import { StreamableHTTPClientTransport } from "@modelcontextprotocol/sdk/client/streamableHttp.js";

const connection = await node.mcp("notes", { signal });
const client = new Client({ name: "research", version: "1" });
await client.connect(
  new StreamableHTTPClientTransport(new URL(connection.url), {
    fetch: connection.fetch,
  }),
);
try {
  const catalog = await client.listTools();
  // Use actual catalog names/schemas and check native tool error results.
} finally {
  await client.close();
}
```

`connection.fetch` sends the token only to the exact configured MCP endpoint. There is no total client timeout cutting off SSE; native clients/callers own cancellation and stream/session cleanup. `node.publicMCP(name)` resolves the existing MCP-only tunnel's HTTPS endpoint, when explicitly enabled and ready. Public tunnel/native hosted-model execution is not exercised by the local integration suite.

`node.harnessProfile(name, {signal})` returns `{profile, provider, mcp}`, where `mcp` is a `ReadonlyMap<string, MCPConnection>`. Resolution checks the profile and every dependency in one request. It neither probes upstream readiness nor starts a harness. Connection-wide MCP grants include write tools and future tools; a read-only prompt is not authorization. The [Codex relay](../../examples/alpha/events.md#run-the-codexopencode-event-relay) resolves a profile and runs the native Codex SDK in its own JavaScript process without a Go launcher. That example is Node-specific; the core is not.

## Durable events

```ts
const inbox = await node.subscribe<{ text: string }>(
  "research",
  "research.requested.v1",
  { signal },
);

await inbox.run(
  async (event, context) => {
    // T is a compile-time assertion: validate untrusted payloads yourself.
    if (typeof event.payload?.text !== "string") {
      throw new Error("Invalid request");
    }
    const result = await processRequest(event.payload.text, context.signal);
    // This explicit context preserves correlation/causation on the same node.
    await context.publish("research.completed.v1", { result });
  },
  { signal },
);

// In an independently authorized producer:
const id = await producer.publish("research.requested.v1", { text: "hello" });
```

- Register an inbox **before** publishing work that must wait while its consumer is offline. Creating one does not replay earlier history. Ownership follows the authenticated client, not its display name.
- Success acknowledges; a thrown/rejected handler fails. The server retries after one and two seconds, then retains the third failure. No exception contents are sent to the broker.
- Caller cancellation releases the lease using independently bounded cleanup. `run` returns normally for caller cancellation; transport/auth/protocol failures reject. Applications own supervision and reconnection. A subscription object cannot run concurrently, but can run again after it stops.
- Handlers run serially and receive a signal ending two seconds before lease expiry. Honor it; the SDK cannot forcibly stop code that ignores cancellation. There are no lease heartbeats. Different subscription names create fanout, not a worker pool.
- Publish returns an accepted event ID after durable commit. Delivery is at-least-once; use the event ID to deduplicate side effects. Follow-up publishing and input ACK are **not atomic**. `context.publish` preserves lineage, not exactly-once behavior.
- The encoded payload limit is 512 KiB of UTF-8 JSON, matching Go's encoding of `<`, `>`, `&`, U+2028 and U+2029 as Unicode escapes. This prevents Go's delivery encoder from expanding a TypeScript-accepted payload beyond the shared response limit. Non-finite numbers, undefined values, functions, symbols, bigints and circular structures are rejected. Represent large integers as strings if exact JavaScript precision matters. `publishedAt` is an RFC3339 string; milliseconds parsed in JavaScript do not preserve Go's sub-millisecond timestamp precision.

## Errors and cancellation

Control operations throw `AlloyError` with `code` (`invalid_argument`, `unauthorized`, `forbidden`, `http`, `transport`, `protocol`, `aborted`, `timeout`) and optional HTTP `status`. Errors deliberately omit response bodies, underlying causes, tokens and private abort reasons. Native SDK calls retain their native response/error behavior.

Connection/profile resolution is bounded by five seconds, including body consumption; event requests use fifteen seconds including the ten-second long poll. Handler completion reporting is bounded by three seconds and remaining lease time. Native connection fetches use their supplied signal, not these control deadlines. A timed-out publication may already have committed: there are no implicit retries.

## Verification and supported scope

Tested on macOS/arm64 with Node **22.23.3**, Bun **1.4.5** and Deno **2.9.6**. These are verified versions, not evidence that every version/runtime works. No runtime dependencies, Node-specific imports or implicit environment/file access exist in the core. Browser-origin HTTP remains unsupported by the server. There is no handshake-only WebSocket `Run`, CLI-managed local binding reader or server-authoring API yet; ordinary HTTP consumers do not require the Go node session either.

```sh
pnpm sdk:test
pnpm sdk:integration
```

Integration requires `node`, `bun`, `deno` and `go` on PATH and fails clearly if one is missing. For an explicitly partial run, use `ALLOY_SDK_RUNTIMES=node pnpm sdk:integration`. To provision the tested extra runtimes transiently without global installation:

```sh
npm exec --yes --package=bun@1.4.5 --package=deno@2.9.6 -- pnpm sdk:integration
```

The same consumer runs against a temporary real Go server on each runtime. It exercises native OpenAI and MCP JavaScript SDKs against local upstream fixtures, scoped grants, revocation, offline inboxes, retries, failed deliveries, cancellation/release, streaming, redirect rejection and payload boundaries. Both public clients use the same HTTP registrations (one bearer, one API-key header). A Go publisher queues lookups; the TypeScript worker reads records and publishes correlated results, and a separate Go subscriber receives them. A separate isolated probe records environment proxy behavior with disposable tokens. No real account, public tunnel, paid inference, actual Notion data or production credentials are used. The shared [protocol snapshot](../protocol/README.md) has Go/TypeScript drift tests.

`pnpm sdk:test` builds the package, checks its declarations against native SDK consumers and runs the unit/architecture suite. The same JavaScript assertions can also run with `bun test sdk/typescript/test/` or `deno test --no-check --allow-read --allow-env --node-modules-dir=manual sdk/typescript/test/`. Deno's runtime-only unit invocation skips typechecking the Node-oriented test-tool declarations; package/API declarations are checked separately by TypeScript, not waived for the SDK.

The TypeScript Codex / Go OpenCode [container smoke test](../../examples/alpha/events.md#test-the-four-event-nodes-in-linux-containers) additionally checks the native harness relay against synthetic inference and notebook tools. Its harness runtimes are independent of the core's runtime-neutral design; passing fixtures is not a live provider-entitlement or real Notion compatibility claim.
