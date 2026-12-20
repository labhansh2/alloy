# TypeScript nodes and the shared protocol: delivery plan

**Proposed · one implementation PR against `main`, no stack.** Baseline: `ec59202` plus the [development priorities](../../AGENTS.md) in `d85b50c`. The [previous plan](../archive/plans/go-embedding.md) established the Go embedding workflow. This milestone tests that workflow from a second language using explicit credentials.

## Outcome

A Go server grants a worker access to an HTTP service and two event subjects. Replace the Go worker with a TypeScript process using equivalent grants. It can consume a job, fetch a record with standard Web APIs and publish a correlated result. Register a second service with different upstream authentication. Only the server configuration, grants and service name supplied to the worker change. The same compiled SDK works for both.

Proposed TypeScript inside a worker with an [explicit trusted transport](../../sdk/typescript/README.md#choose-the-transport-explicitly):

```ts
const records = await node.http(serviceName, { signal });
const response = await records.fetch(new URL("records/42", records.baseURL), {
  signal,
});
if (!response.ok) throw new Error(`records: ${response.status}`);
const record = await response.json();
```

The application owns payload types, response handling and retries. Go owns authorization and upstream credentials. The TypeScript process needs no Go helper or vendor-specific binding.

## Architectural review

### What already works

- [Go wire declarations](../../internal/wire/) own routes, limits and messages. The [Go drift test](../../internal/sdkprotocol/fixtures_test.go) checks real values against [the shared snapshot](../../sdk/protocol/v1.json). TypeScript maintains a small [wire mapping](../../sdk/typescript/src/protocol.ts). The snapshot carries no version negotiation or stability promise.
- [TypeScript](../../sdk/typescript/src/index.ts) already supports providers, local and public MCP, profiles and durable events. Its dependency-free core uses Web APIs. [Go nodes](../../node/README.md) also support named discovery, a persistent session and general HTTP.
- The [Go fixture](../../sdk/typescript/test/fixture/main.go) runs a real server and Go peers. The [same consumer](../../sdk/typescript/test/conformance.mjs) exercises native clients, grants, event lineage, cancellation, limits and revocation on Node, Bun and Deno in [CI](../../.github/workflows/ci.yml). The three runtimes check JavaScript portability. The independent Go client tests the language boundary.

### Where the boundaries fail

- [Go HTTP resolution](../../node/http.go) works without a session. TypeScript and the shared snapshot omit it. This is a bounded test of how another language can reuse existing server behavior.
- Constant equality cannot show whether clients interpret denials, credential scope and cancellation consistently. Run the same observable cases through both public clients.
- [Profile parsing](../../sdk/typescript/src/profiles.ts) explicitly recognizes Codex and OpenCode. A third family currently requires client changes. Keep validation intact. Carry this constraint into the harness design review rather than introducing an unchecked payload now.

## Design constraints and decision gates

1. **Classify each change.** A preset behind an existing operation should work with unchanged clients. A changed node contract requires review of both clients and shared tests. Go-only hooks, discovery and lifecycle have no automatic TypeScript counterpart.
2. **Keep one policy owner.** Go registers resources, enforces grants on each request, applies upstream auth and owns delivery state. Clients validate data, constrain credential destinations, implement cancellation and expose native settings. Reuse existing routes and tests. No second schema, generator or language-specific server endpoint.
3. **Compare observable behavior.** Check status, destination, payload meaning and event lineage. Compare exact bytes where limits require it. Ignore incidental header ordering and error wording. Document legitimate runtime differences, especially proxies, deadlines and abort handling.
4. **Preserve authority.** Retain explicit endpoint validation, loopback/container restrictions, bounded control requests, browser-origin rejection, redaction and no automatic retries. A connection retains the client's existing grants. Avoid a new raw token getter for HTTP; Go's [service connection](../../service/connection.go) exposes a base URL and authenticated client. Native responses remain caller-owned.

## Delivery order and parallel work

One change demonstrates an existing Go capability in TypeScript and makes regressions fail existing checks. The snapshot, consumer and conformance cases must agree at merge. Separate PRs would either duplicate fixture edits or temporarily leave the contract untested. No parallel worktree or prerequisite implementation is needed.

Review in order: contract and outcomes, SDK changes, real-server evidence, guides. Keep commits independently green. If a server authorization flaw or necessary protocol redesign emerges, propose a separate focused change against `main` and rebase after it lands if required. Harness research can proceed independently.

## PR 1 — Resolve HTTP services in TypeScript and verify the shared contract

**Dependencies:** none. **Base:** `main`. **Branch:** `feature/typescript-node-protocol`. **Scope:** existing explicit-credential operations. No production server changes expected.

### File ownership

- `sdk/protocol/` and `internal/sdkprotocol/fixtures_test.go`: extend the existing snapshot and drift test with the HTTP prefix and a named example derived from `wire.HTTPAccessPath` and `wire.HTTPGatewayPath`. Verify the actual TypeScript mapping. Document method, path, auth and response semantics in the [protocol guide](../../sdk/protocol/README.md).
- `sdk/typescript/src/`: add `AlloyNode.http(name, options?)` and export the minimal connection type. Reuse existing access checks, name validation, error handling and authenticated subtree fetch logic. Preserve exact MCP endpoint checks and independent provider grants.
- `sdk/typescript/test/` and its Go fixture: add public type checks and negative transport cases. Exercise Go `Node.HTTP` and TypeScript `node.http` against the same synthetic services. Share language-neutral inputs and expected outcomes under `sdk/protocol/` where both runners need them. Keep executable setup and assertions in the runners. Use existing CI commands.
- Update the [TypeScript README](../../sdk/typescript/README.md), [reference](../sdk-reference/typescript.md), [reference index](../sdk-reference/README.md), [node guide](../node.md), [SDK guide](../sdk.md) and current capability summaries. Mark intentional Go-only features.

### Acceptance

- [ ] **Resolve and use.** Both clients send authenticated `GET /alloy/http/{name}`. Only 204 resolves to `/alloy/http/{name}/http/` on the configured origin. Resolution makes zero upstream calls. Check the native request path, query, body and upstream credential substitution. No persistent handshake required.
- [ ] **Change the registration.** Run the same compiled consumer against two previously unknown service names with different authentication. Adding the second service changes no SDK or protocol fixture. A provider grant with the same name remains insufficient.
- [ ] **Deny and revoke.** Compare 401 for invalid or revoked tokens and 403 for missing grants or unknown services. Revoke after resolution and reuse the old connection. Distinguish an access-check error from a native gateway response. Denied calls never reach the upstream.
- [ ] **Protect transport.** Exercise sibling paths, ambiguous encodings, cross-origin requests and redirects. Capture no credential at a second origin. Verify caller auth replacement, cookie and proxy header stripping, redaction, unexpected control statuses, abort and stream cleanup. Keep the disposable proxy probe.
- [ ] **Cross languages.** Extend the Go → TypeScript → Go event round trip with the HTTP lookup. Assert the record and correlation/causation, then confirm acknowledgement. Retain boundary encoding, lease release, failure/redelivery and profile coverage. Isolate consumers so they cannot steal each other's leases.
- [ ] **Prove drift detection.** Temporarily perturb a route or expected outcome on one side. Verify the relevant test fails and restore it before review. Record the detecting check and any remaining runtime differences.

## Common merge gate and ongoing portability check

Follow [project guidance](../../AGENTS.md). Run `git diff --check`, repository formatting, `pnpm format:check`, `gofmt -l .` (empty), `go test ./...`, `go vet ./...`, `go build ./...`, `GOOS=windows GOARCH=amd64 go build ./...`, `staticcheck ./...` where available and race tests on affected Go packages. Verify changed links and examples.

Run `pnpm sdk:test` and `pnpm sdk:integration` with Node, Bun and Deno. Report each runtime separately. `ALLOY_SDK_RUNTIMES=node pnpm sdk:integration` is a partial check. Require the full CI matrix before merging. Use synthetic secrets and upstreams.

For subsequent PRs touching the node boundary, answer: **What changed on the wire? Could the existing client consume it? Which shared test proves that?** Reuse the suite continuously. Measure portability by conformance and whether a new resource forces an SDK release. A genuine new operation can justify new SDK work.

**Deferred:** Python, npm publishing, named discovery in TypeScript, persistent WebSocket sessions, CLI parity, remote networking, YAML, new profile formats and harness integrations. After this PR, test the next harness proposal against an unchanged TypeScript client before committing to a format. Preserve dependency checks, credential boundaries and native SDK ownership.
