# Shared HTTP gateway: architecture and delivery plan

**Archived: completed in [#16](https://github.com/labhansh2/alloy/pull/16) through [#22](https://github.com/labhansh2/alloy/pull/22) on 18 December 2026.** The findings and instructions below describe the original rollout. Baseline: `02192bd`. For current behavior see [server processing](../../server.md#current-server-request-processing), [security boundaries](../../security.md), and the [service API](../../sdk-reference/service.md).

## Decision and evidence

Build on `internal/http/gateway`. One engine should execute authorized exchanges for general HTTP, inference providers and Streamable HTTP MCP. Keep protocol decisions close to their adapters. Make upstream authentication a gateway capability with declarative defaults and a trusted Go escape hatch. A new request-based method should require a declaration, adapter and composition changes without edits to the forwarding loop, grants or unrelated drivers.

At the baseline, `server/http.go` uses the gateway directly. `server/providers.go` goes through a field-for-field wrapper in `internal/provider/proxy`. `internal/mcp/proxy` separately implements buffering, deadlines, authentication, redirect handling, streaming and cleanup. `internal/http/verification.go` repeats policy, authentication and destination checks for explicit probes. `server/auth.go` combines binding and store selection with construction of all methods. `service.Driver` describes only part of the behavior the server detects.

Local loopback checks found three discrepancies to turn into permanent regressions:

- Both gateways forwarded arbitrary headers on upstream 103 responses. Go's reverse proxy can write informational headers before the final response hook.
- HTTP/provider forwarding exposed a `Set-Cookie` trailer after filtering final headers. MCP already suppresses late trailers.
- Go MCP registration accepted `Mcp-Session-Id` as an API-key destination. A sessionless request sent the test key as the upstream session ID. This needs an operator misconfiguration; the baseline JSON validator also lacked this reservation.

These checks used synthetic values. They establish metadata exposure and a configuration collision; they do not establish live credential loss. Aggregate resource demand is a separate concern: HTTP/provider body limits bound each upload, while at the baseline only MCP bounded concurrent exchanges.

## Target ownership

- **`server/`** authenticates Alloy clients, checks grants, expiry and revocation per exchange, resolves named profiles, selects stores, coordinates explicit setup/logout and publishes resource-scoped verification evidence. Keep resource registration, credential sharing and grants independent. Access checks never initiate upstream traffic.
- **`service/`** owns public HTTP declarations, named references and the trusted driver contract. Evolve `service.HTTP`, `RequestPolicy`, `Auth`, `Custom` and `Driver` in place. `internal/serverdefinition/` and `cmd/alloy/` validate and compose data into the same registrations. Definitions contain no secrets, callbacks or executable extensions.
- **`internal/http/` and `internal/http/gateway/`** own shared outbound policy, credential application, key and OAuth mechanics, request preparation and one forwarding engine. Accept narrow internal settings. Preserve the import restrictions tested by `internal/architecture`; no imports of SDK facades or integrations from the foundation.
- **`provider/` and `internal/provider/presets/`** supply supported methods, approved endpoints, mandatory policy and native settings. Preserve Google sanitization and OpenAI Sign in with ChatGPT (SIWC) constraints. Provider grants remain distinct even for identical HTTP targets.
- **`mcp/`, `internal/mcp/proxy/` and `internal/mcp/auth/`** own exact-resource routing, method and metadata allowlists, session admission and translation, challenge interpretation, discovery and audience checks. Supply those decisions to the engine without running a second proxy.
- **`credentials/` and `internal/credentialstore/`** retain the injectable locked record contract and encrypted persistence. Preserve namespace, binding and record semantics described in [credential storage](../../../credentials/README.md). Nodes and native SDKs receive only Alloy authority.

## Exchange contract

After server authorization, execute the following in order. This is an ordering contract, not a public chain of interchangeable callbacks.

1. **Admit and bound.** Enforce protocol eligibility, per-resource capacity and any session reservations before buffering. Bound reads, writes and the complete exchange, propagate caller cancellation, and enforce upload limits before authentication. Reject excess work without waiting or contacting upstream.
2. **Route and sanitize.** Derive the target from the registered base and safe relative path, or the exact MCP resource. Reject traversal, CONNECT, upgrades, disallowed queries and caller host overrides to the upstream. Remove ambient credentials, cookies, forwarding identity and unsupported trailers. Apply protocol allowlists and server-owned session mapping.
3. **Apply declarative policy.** Compile and copy configuration at registration. Preserve required preset restrictions when merging operator settings. Apply stripping and nonsecret fixed headers before credentials. No arbitrary destination rewrites or credential templates.
4. **Authenticate and guard.** Invoke the selected adapter on the prepared request. Enforce the approved scheme, authority, host and path after mutation, including encoded forms. Only HTTP/provider drivers may add query credentials or signatures. MCP must retain its exact URL and protected protocol fields. Fail closed before transport on any violation.
5. **Send and observe.** Use an owned transport with ambient proxies disabled and bounded dialing, TLS and response headers. Never follow redirects or add application retries. Allow a scoped observer to consume challenge metadata or record evidence before downstream exposure. Never replay an operation after an auth failure.
6. **Filter and stream.** Protect informational headers, final headers and trailers independently. Suppress upgrades and redirects; remove cookies and challenges. Apply MCP's stricter allowlist, translate session IDs and sanitize upstream MCP 401 as 502. Preserve supported native statuses, bodies and incremental SSE flushing. Bodies are opaque and may contain sensitive data.
7. **Release.** Close bodies, release slots and pending reservations on every exit, including disconnects, failed auth and stream errors. Close owned idle connections on shutdown. Keep errors and logs free of credentials, challenge contents and signed URLs.

Explicit verification shares preparation, authentication and destination enforcement. It has no caller authority, session handling or downstream stream. Preserve safe relative GET/HEAD, the independent ten-second deadline, bounded response headers, status-only evidence and prompt body closure. Candidate managed keys must pass all configured probes on affected bindings before replacement. Preserve per-resource, effective-credential evidence, stale detection and passive 401/403 observations without deleting credentials.

## Authentication design

Separate credential source, lifecycle and application. The server resolves compatibility and coordinates a profile once; the selected adapter owns method-specific validation, acquisition, renewal and application. The gateway invokes compiled behavior without branching on vendor or auth method. Keep the public-to-internal mapping at the composition boundary. One explicit selection per binding remains sufficient.

- Maintain managed and environment keys, bearer application, generic OAuth with PKCE and policy constraints, MCP OAuth, native MCP negotiation, explicit no-auth and `service.Custom` via `server.WithAuthDriver`. Only native MCP may perform its documented initial negotiation without configured credentials. No implicit anonymous or alternate-source fallback.
- Factories construct trusted Go drivers without side effects. Driver methods must be safe for concurrent use. Inspection must not renew, prompt or contact upstreams. Login is explicit. Traffic may coordinate refresh under the record lock; preserve cancellation, identity, refresh rotation and retained registrations. Never hold the global server lock across network I/O. Shared profiles must retain origin/application or exact-resource binding as applicable, including account and source checks on every use.
- Distinguish setup and inspection from per-request application. Name optional capabilities used today for logout, credential evidence and response observation. Specify when each runs, what it may see, and how failures propagate. Opaque drivers without comparable evidence remain stale. Keep protocol-specific response interpretation outside the generic engine.
- For body signing, allow an independent reader over the bounded upload and define the final application point after routing and policy. No subsequent application rewrite may change signed inputs. Document which fields the HTTP transport still controls. Verify with a synthetic driver. This does not promise compatibility with a particular signing scheme.
- Transport identity would have to be configured before pool creation and isolated by identity, including probes and rotation. A future transport-only method should not require a dummy request mutator. Challenge-driven retries would require explicit replay semantics. Defer those contracts until a concrete method warrants them. Do not expose arbitrary transports, registration plugins, generic middleware, multi-method chains or executable configuration.

## Delivery rules

Each numbered section is one independently mergeable PR against a tested base containing its dependencies. Read `AGENTS.md`, the relevant current behavior references and affected tests first. Use the architectural evolution and review workflows for boundary changes. Trace callers, including SDKs, CLI composition, schema validation, fixtures and examples. Migrate affected consumers and delete replaced paths in the same PR. No temporary duplicate engines, unused interfaces, skipped regressions or compatibility shims. Preserve existing credential data and grants. Update package guidance in `AGENTS.md` when ownership changes.

**Decision gate:** if a phase needs a material departure, stop that work before implementation. Record the proposed change here with affected owners, alternatives, security and data consequences, migration, verification and dependency impact. Obtain explicit maintainer approval and record the decision and revised plan before proceeding. Examples include weakening target or session checks, changing credential bindings or persistent formats, permitting replay, introducing parallel engines or granting new extension authority. Unrelated redesigns remain out of scope.

**Common merge gate for every PR:** run `pnpm format`, `pnpm format:check`, `gofmt -l .` (empty), `go test ./...`, `go vet ./...`, `go build ./...` and `GOOS=windows GOARCH=amd64 go build ./...`. Run `go test -race` on affected packages, including `./server` for forwarding or lifecycle changes. Run static analysis where available and `pnpm sdk:test` plus `pnpm sdk:integration` for affected native SDK contracts. Check local documentation links. Use loopback servers, fake stores and synthetic secrets; report unavailable checks and untested live integrations. Every PR must work without a later PR, pass the relevant phase checks below and leave no unapproved changes in behavior.

## PR 1 — Close response metadata gaps

**Progress:** Merged in #16 (`e55b2fd`). All three entry points use the shared response safeguards, with MCP retaining its final-header allowlist and suppressing all trailers. No implementation work remains for this phase.

**Dependencies:** none.

**Scope and owners:** `internal/http` owns common response safeguards. Apply them to `internal/http/gateway` and `internal/mcp/proxy` at their existing forwarding boundaries. Keep MCP-specific filtering local.

**Constraints:** final response hooks alone cannot protect earlier writes or trailers populated at EOF. Suppress upstream informational metadata by default. Preserve downstream flushing, deadlines, cancellation and ordinary upload behavior, including `Expect: 100-continue`.

**Acceptance:** neither path exposes disallowed informational metadata, cookies or challenges through final headers or trailers. MCP exposes no trailers. Retain supported HTTP trailers only under the same restrictions as final headers. Reject 101 without upgrading.

**Verification:** use real loopback HTTP clients with informational response tracing and fully drained bodies. Exercise 103 followed by success and failure, declared and late trailers, 101, redirects, normal JSON, SSE first-byte delivery and cancellation. Cover HTTP, provider and MCP entry points.

**Non-goals:** request policy, auth declarations, engine consolidation and response body inspection.

## PR 2 — Protect credential placement

**Dependencies:** none.

**Progress:** Merged in #17 (`b9454bd`). The combined gate for #16 and #17 passed, including race detection and SDK integration on Node.js, Bun and Deno.

**Scope and owners:** `internal/http` owns common header validation and caller-authority removal. MCP owns its additional reserved fields. Use those rules in `server` binding and `internal/serverdefinition` validation, including resolved profile applications. Enforce protected fields after trusted MCP request mutation in `internal/mcp/proxy`.

**Constraints:** distinguish permitted credential headers from static header settings. Reject transport, cookie, forwarding and protocol control collisions case-insensitively. Reserve MCP session, negotiation, method, parameter and resumption fields. Preserve explicit bearer and approved vendor headers.

**Acceptance:** invalid declarations fail before setup or network activity, even when reusing an existing runtime. A custom driver cannot introduce, delete or replace protected MCP routing metadata. The same forwarding-header families are protected in caller stripping, static policy and credential placement.

**Verification:** pair Go and JSON cases for inline and named keys, mixed case, alternate forwarding headers and unrelated valid custom headers. Test sessionless and established MCP requests, malicious mutation, valid API keys and mandatory Google policy. Assert rejected requests never reach upstream.

**Non-goals:** new methods, credential migration, changing grants or rewriting response handling.

## PR 3 — Establish the shared HTTP execution path

**Dependencies:** PRs 1 and 2.

**Progress:** Merged in #18 (`d5fed04`). HTTP and provider bindings now register directly with the same gateway and share request preparation with verification probes. The provider wrapper is removed and its tests moved to the gateway. MCP migration follows in PR 4.

**Scope and owners:** `internal/http/gateway` owns HTTP/provider exchange mechanics and their contract tests. `internal/http` factors shared request preparation for forwarding and `Probe`. `server/http_connection.go` composes policy and evidence. Register providers directly with the gateway; remove `internal/provider/proxy` and migrate its tests.

**Constraints:** preserve provider policy and independent access checks, existing limits, safe path joining, observation order and probe-specific restrictions. Keep the existing MCP adapter operational until PR 4. Extract only behavior used by current consumers.

**Acceptance:** HTTP and providers use one registration-to-execution mapping for common settings. Probe and forwarding use the same credential application and destination guard. No forwarding wrapper or duplicated provider configuration remains. Evidence stays scoped per binding.

**Verification:** compare HTTP and provider requests for path, query, binary body, stripped authority, limits, streaming and errors. Exercise equivalent probes with signed queries, forbidden host/path changes, candidate replacement failure, credential rotation, stale evidence and preset overlays. Check imports and references to the removed package.

**Non-goals:** moving MCP sessions, changing provider features, expanding public authentication or changing capacity defaults.

## PR 4 — Move MCP onto the shared engine

**Dependencies:** PR 3.

**Progress:** Merged in #19 (`9c59cfe`). The gateway executes exact-resource exchanges with MCP session and metadata policy. PR 7 covers HTTP/provider capacity defaults.

**Scope and owners:** move common MCP forwarding into `internal/http/gateway`. `internal/mcp/proxy` supplies exact endpoint, allowed metadata, session reservation/translation and response decisions. `internal/mcp/auth` retains native challenge and discovery behavior. `server/mcp.go` supplies authorized client identity.

**Constraints:** the gateway must not import MCP. Maintain independent session and request capacity, owner isolation, fixed expiry, health of sessionless requests, native negotiation and exact audience checks. Validate responses before committing new mappings or emitting headers.

**Acceptance:** one reverse proxy execution path owns reads, deadlines, admission slots, transport, guards, metadata protection, flushing and cleanup. No MCP-specific forwarding loop remains. Preserve MCP 401 handling, DELETE/404 invalidation and rejection of changed upstream IDs.

**Verification:** run shared exchange cases against MCP, including PRs 1 and 2 regressions. Run native JSON/SSE clients, both supported protocol versions, resumption, foreign/expired sessions, simultaneous initialization at capacity, auth failure, revocation, disconnect, shutdown and tunnel route isolation under race detection where applicable.

**Non-goals:** tool dispatch, protocol translation, new protocol versions, persistent sessions or new public routes.

## PR 5 — Separate profile coordination from method construction

**Dependencies:** PR 3. May proceed alongside PR 4 under the worktree rules below.

**Progress:** Merged in #20 (`b675132`). The combined gate for #19 and #20 passed. `server/auth_binding.go` validates each consumer before runtime reuse. `server/auth.go` selects stores and coordinates shared profiles and explicit operations. `server/auth_methods.go` constructs drivers from validated declarations using the existing managers. The gateway runtime contract and persisted binding encodings are unchanged.

**Scope and owners:** split `server/auth.go` by responsibility. Keep binding, shared-runtime coordination, store selection and explicit operations in `server`. Isolate method-specific construction at the Go composition boundary; use existing `internal/http` key/OAuth and `internal/mcp/auth` managers. Keep public declarations in `service` and protocol packages.

**Constraints:** preserve the current runtime contract consumed by gateways in this phase. Keep the credential backend opaque. Validate each consumer before runtime reuse. Preserve binding encodings, namespaces, record locks, replacement rules, setup guidance and sanitized errors.

**Acceptance:** common profile coordination no longer constructs each method inline. Method-specific validation and lifecycle logic have a single owner per method. Adding a method has a clear composition point without introducing a dynamic registry. Existing stored credentials remain readable and incompatible records fail closed.

**Verification:** test pre-change binding fixtures, shared versus conflicting applications, concurrent refresh, cancellation, failed replacement, logout, retained SIWC registration, environment keys, custom stores and no-I/O inspection. Exercise Go and CLI definitions, MCP-native setup and OAuth identity restrictions.

**Non-goals:** modifying forwarding or observer contracts, adding methods, changing persisted formats or redesigning provider APIs.

## PR 6 — Formalize gateway authentication capabilities

**Dependencies:** PRs 4 and 5.

**Progress:** Merged in #21 (`b543b87`). The [trusted driver contract](../../sdk-reference/authentication.md#trusted-driver-dependency) names optional capabilities and defines signing over independent bounded readers. Custom MCP observation receives only status and challenges. Native initialization validation remains internal. PR 7 covers capacity.

**Scope and owners:** `service` documents trusted Go capabilities; `server` maps them to narrow internal settings. `internal/http` and the gateway enforce application order, bounded body access, guards and observation. Migrate current anonymous `Logout`, `CurrentBearerCredential` and `ObserveResponse` assertions and affected drivers together.

**Constraints:** preserve declarative use without callbacks. Optional capabilities must have real consumers. Keep observation scoped to required metadata, protect session and target fields, and preserve protocol-specific error handling. Never give drivers grant authority or require credentials in definitions.

**Acceptance:** an injected test driver can sign the prepared method, target, chosen headers and body without consuming or altering forwarded bytes. Verification uses equivalent preparation. Existing simple keys remain simple. Explicit lifecycle and response capabilities have documented cancellation, concurrency, failure and ordering semantics. No hidden method discovery remains for migrated capabilities.

**Verification:** test empty, binary, maximum and oversized uploads, policy-before-signing, signed query preservation, cancellation, observer failure, opaque evidence, forbidden mutations, and no retries or secret-bearing errors. Run existing key, OAuth, custom and native MCP suites and public examples.

**Non-goals:** shipping HMAC, SigV4, Basic, mTLS or client credentials; arbitrary hooks, automatic challenge replay or changing storage.

## PR 7 — Bound concurrent work across resource types

**Dependencies:** PR 6. Build on the single admission path from PR 4.

**Progress:** Merged in #22 (`0b27062`). All three resource types use one admission path with independent slots per registration. HTTP and providers default to 32 exchanges; MCP keeps 64 and its separate session limits. The 1024 ceiling bounds explicit overrides, including previously unbounded MCP settings. See [gateway behavior](../../server.md#native-http-gateway-behavior) for sizing and the implementing PR for measurements. No planned phases remain.

**Scope and owners:** `internal/http/gateway` enforces per-resource capacity. Expose limits through `service.HTTP`, provider embedding and the existing MCP settings. Align Go, JSON schema, validation, CLI composition and SDK reference defaults.

**Constraints:** preserve MCP's 64-exchange default and separate session limits. Define and document a finite HTTP/provider default using measured memory and streaming behavior in the PR. Zero selects the documented default; reject negative and unsafe values. Acquire before buffering or authentication, hold through streaming, release on every exit. Sharing auth must not share admission capacity.

**Acceptance:** saturated resources return 503 promptly without upstream work; other resources remain usable. Capacity recovers after cancellation, timeout, failed authentication and partial streams. Preserve existing upload and deadline defaults.

**Verification:** use deterministic blocked streams and slow uploads to test the exact boundary, independent resources, slot recovery and shutdown. Exercise Go/JSON parity and invalid values. Report reproducible before/after concurrent request counts, memory, latency and saturation behavior with workload and environment; avoid timing-sensitive performance thresholds in unit tests.

**Non-goals:** distributed quotas, per-client fairness, automatic retries, adaptive tuning or provider-specific optimization.

## Original worktree scheduling

Use one branch and worktree per PR from a base containing all listed prerequisites. For example, from a clean `main` containing this plan, run `git worktree add ../alloy-proxy-responses -b fix/proxy-responses main` for PR 1. Use distinct names for other worktrees. Never share generated files, live credential stores or test ports between them.

- **PRs 1 and 2:** independent response and request fixes. Keep response helpers and tests separate from request validation. Both may touch different sections of the MCP adapter; coordinate those edits and rerun both regression sets on the combined base before PR 3.
- **PRs 4 and 5:** branch from merged PR 3. PR 4 owns the gateway and `server/mcp.go`; PR 5 owns auth construction behind the unchanged runtime contract. Keep shared fixtures and ownership documentation coordinated. If a cross-branch contract change is needed, serialize the work and apply the decision gate where material.
- **PRs 3, 6 and 7:** sequential integration points. Do not build against unmerged assumptions. After each parallel pair, integrate one branch at a time, update the second from the merged base and rerun the common gate. Review the combined diff for duplicate paths and boundary regressions before starting dependent work.
