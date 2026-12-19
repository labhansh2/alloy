# Go embedding, local discovery and access: architecture and delivery plan

**Archived: completed on `main` through `47b46dc`.** For current behavior see the [Go server reference](../../sdk-reference/server.md). The original review below describes the baseline at `6e7e025`. Phase numbers below refer to the [delivery plan](https://github.com/labhansh2/alloy/pull/24).

- Phase 1: [authorization #26](https://github.com/labhansh2/alloy/pull/26) (`40aaacf`). Phase 2: [discovery #25](https://github.com/labhansh2/alloy/pull/25) (`f1251d8`).
- Phase 3: [ownership #27](https://github.com/labhansh2/alloy/pull/27) (`3ff628b`). Phase 4: [storage #29](https://github.com/labhansh2/alloy/pull/29) (`4c6deac`).
- Phase 5: [server lifecycle #30](https://github.com/labhansh2/alloy/pull/30) (`4ae2255`). Phase 6: [isolated client #28](https://github.com/labhansh2/alloy/pull/28) (`21c3377`).
- Phase 7: [workflow and guides #31](https://github.com/labhansh2/alloy/pull/31) (`47b46dc`).

### Review evidence

On macOS arm64, `go test -race ./server ./cmd/alloy ./internal/localstate ./node` covered grants, migration, discovery, lifecycle and CLI control isolation. The [process suite](../../../examples/go-embedding/README.md) passed twice with `go test -race -count=2 ./examples/go-embedding`, including graceful and forced restarts. The [Docker suite](../../../examples/isolated-client/README.md) passed with `DOCKER_CONTEXT=colima-alloy-alpha ALLOY_TEST_DOCKER=1 go test -race -count=1 ./examples/isolated-client` against Linux arm64. Selected server and discovery tests also passed inside Linux. Upstreams were synthetic and the harness check rendered configuration only. Windows was cross-built; discovery requires Linux or macOS with cgo on macOS.

The review found an unbounded wait on the storage ownership lock. Phase 4 now bounds registration waits and honors startup cancellation. Legacy inbox ownership requires explicit attribution. See the [server reference](../../sdk-reference/server.md) for the resulting contracts.

## Outcome

Start a capability server from a Go program. Launch an existing application independently, give it a server name and let it use the server without an Alloy project, registration, CLI process, `server.json` or manually distributed local token. Run a less trusted worker in an isolated container against the same server with explicit grants.

Proposed Go usage (the access option is new):

```go
srv := server.New(
    server.WithName("teralith"),
    server.WithAccess(server.SameUser()),
    server.WithAuthDriver("company", factory),
)
```

Register resources with the existing Go methods. After registering a provider and before `Run`, the host can also call:

```go
err := srv.AddClient("builder", server.Client{
    Token:     token,
    Providers: []string{"build-model"},
})
```

The applications choose one of the existing node configurations:

```go
local, err := node.New(node.Config{
    Name: "research-worker", ServerName: "teralith",
})
```

```go
worker, err := node.New(node.Config{
    Name: "builder", ServerURL: serverURL, ClientToken: token,
})
```

The host supplies the scoped token securely. The local application never handles a token directly. A server with only `WithName` stays private to explicitly authorized clients. No dedicated personal-server constructor. A native client may use a gateway without a persistent node connection.

### Workflows to design against

- **Persistent personal assistant:** a watcher publishes work while the assistant is offline. Restart both processes, reconnect by name and finish the pending delivery. Changing the port or rotating the local secret must preserve the inbox.
- **Last Software Company:** trusted coordinators request and evaluate software, including potential replacements for existing tools. An isolated builder gets one model and a narrow result channel. Adding another worker should require only its own grants and deployment.
- **IT maintenance:** devices report inventory and patch status. A reporting agent cannot act as a separately authorized remediation worker. Exercise that separation locally; fleet enrollment, remote access and repair automation are outside this milestone.
- **Business intelligence and managed agents:** a scheduled reader publishes a report for independent consumers. Replace one consumer or launch two instances without forcing the rest into a shared project or process manager.

Use these as design checks. The deliverable is the reusable Go capability demonstrated by the first two workflows.

## Architectural review

### What already works

- [Server registration](../../../server/server.go) and [CLI composition](../../../cmd/alloy/compose.go) already support incremental Go registration. Keep `AddAuth`, `AddHTTP`, `AddProvider`, `AddMCP` and `AddHarnessProfile`. HTTP, providers and MCP already share the forwarding engine. A new whole-server definition, gateway migration or JSON compiler would duplicate existing responsibilities.
- [Custom authentication](../../../service/service.go) already separates a declaration (`service.Custom`) from a trusted factory (`WithAuthDriver`). [Method construction](../../../server/auth_methods.go) binds the endpoint and credential store. Drivers inspect, log in and authenticate upstream requests, with optional capabilities. They do not identify incoming Alloy clients. Preserve explicit setup, offline inspection and server-side upstream secrets. Future hooks can have their own typed contracts when needed.
- [Scoped clients](../../../server/clients.go) already have token digests, registration-time grant checks, expiry and revocation. [Node construction](../../../node/node.go) already rejects mixing `ServerName` and explicit credentials. Preserve both rules. Discovery resolves a binding at construction; plan to construct a fresh node after restart. Do not silently retry an operation under a new identity.

### Where the boundaries fail

1. **Startup and publication have different owners.** [Run](../../../server/server.go) binds an ephemeral loopback port, opens configured event storage and signals listener readiness. The [daemon](../../../cmd/alloy/daemon.go) separately generates secrets, enables broad access, waits for startup, publishes a file and removes it. Embedded Go has no equivalent automatic publication. A daemon lock in a project directory cannot arbitrate all publishers of a name.
2. **Discovery depends on administration.** [Local state](../../../internal/localstate/state.go) follows CLI project locations and reads one record containing both resource and control credentials. [CLI setup](../../../cmd/alloy/setup.go) uses the control half. Node discovery should never need a management secret, a project directory or a CLI command-name reservation.
3. **Names have multiple meanings.** [WithName](../../../server/auth.go) selects managed credential storage. The CLI passes its private account identifier, distinct from the public alias. [Events](../../../internal/events/runtime.go) otherwise default to one user-wide database, with an [exclusive store lock](../../../internal/events/store.go). Two named Go servers can contend or see prior state in sequence. Reusing a name is insufficient proof of ownership of an old database.
4. **Access decisions leak into handlers.** `clientLocked` parses a bearer, recognizes a local digest or scoped client and returns identity and grant data together. HTTP, provider, MCP, harness and event paths each interpret `local`. Harness resolution additionally checks provider and MCP dependencies. A missed check here can change access independently of the client policy.
5. **A label can become an owner.** Local requests take `X-Alloy-Node` or default to `local`; scoped requests use their registered name. [Events](../../../server/events.go) pass that string into subscription, claim and finish; [MCP](../../../server/mcp.go) passes it to [session admission](../../../internal/mcp/proxy/proxy.go). Equal strings can select the same owner when other checks pass. The Go handshake and events send a label; native MCP requests need not. [Connected nodes](../../../server/local.go) track running connections and cannot authenticate later gateway requests.

## Design constraints and decision gates

- **Trust:** same-user mode deliberately grants broad resource access to anyone who can read the protected binding. It is bearer authentication; loopback, a process name and an OS username on a request establish no authority. A program with access to that file can bypass its own scoped token. Use separate OS or container boundaries for isolation. Separating control records prevents accidental disclosure, but cannot isolate mutually untrusted processes with the same filesystem access.
- **Identity:** authenticate each request into a server-owned principal and effective grants. Keep caller labels, event producer display, durable inbox ownership, MCP session ownership and ephemeral connection IDs distinct. A trusted local label can partition inboxes within the shared trust domain. It cannot select a scoped owner. Preserve scoped identity across intentional token rotation. Document the consequences of reusing a registered client name.
- **State:** distinguish discovery alias, stable storage namespace, per-run generation and address. A restart of the same logical server retains its credential namespace and event store. A live alias has exactly one publisher per private root. Reject conflicting durable associations before opening someone else's state. Same-user programs are trusted; this cannot prove that two binaries using identical configuration represent different projects.
- **Explicit decisions before coding the affected phase:** settle how an embedding deliberately reuses or separates a storage namespace (PR 4), how legacy event owners are attributed (PR 3), and what private filesystem guarantees each supported OS provides (PR 2). Record the choices and fixtures in the owning PR. If a choice requires destructive migration, broader authority or a substantially different public API, stop for review. Never infer ownership from a matching label alone.
- **Scope:** Go embedding and the core take priority. CLI, `server.json` and TypeScript may stay stale. Keep existing callers on shared primitives where practical; simplify or retire affected behavior and report losses if necessary. No parity work, duplicate runtime or compatibility layer. CLI authoring, install, supervision, control operations and presentation remain CLI concerns.

## Delivery order and parallel work

Start **1 and 2** together. After **1**, start **3** and **6** independently. After **2**, start **4** without waiting for the other lane. **5** joins **2, 3 and 4**. **7** joins **5 and 6**. The longest dependency chains are `1 → 3 → 5 → 7` and `2 → 4 → 5 → 7`.

- Use one branch and worktree per PR, based on merged prerequisites. Example: `git worktree add ../alloy-access-policy -b refactor/access-policy main`. Isolate test homes, ports, databases, secrets, container names and generated files.
- PR 1 owns request authorization; PR 2 owns binding I/O and CLI control separation. PR 3 changes owner values and event records; PR 4 changes storage selection and names. Coordinate `server/` edits and keep PR 4 out of SQL migration. PR 6 owns only the isolated fixture until PR 7 integrates it.
- Merge independently, refresh the remaining branches and rerun their gates on the combined base. Serialize overlapping contract changes. Each PR must leave working consumers, tests and updated contracts; avoid unused scaffolding. Record actual PR links and merge commits here as work lands.

## PR 1 — Centralize client authentication and grant checks

**Dependencies:** none. **Branch:** `refactor/access-policy`.

Move incoming credential parsing, digest matching, expiry and principal selection behind one internal server boundary. Supply operation-specific authorization methods to HTTP, providers, MCP, harness profiles and events. Keep the optional handshake on the same authentication path. Preserve existing owner values in this PR; PR 3 changes their semantics. Keep upstream drivers and protocol policy independent.

**Acceptance:** handlers contain no local-mode branches or bearer parsing. Cover broad, scoped, absent, invalid, expired and revoked credentials across every route. Test same-named HTTP/provider resources, missing harness dependencies, publish versus subscribe, claim and finish, denied upstream calls and a spoofed node header. Preserve existing response disclosure rules, polling deadlines and the documented scope of revocation for already admitted work. No new policy language or public authentication interface.

## PR 2 — Separate private resource discovery from daemon control

**Dependencies:** none. **Branch:** `refactor/local-discovery`.

Evolve `internal/localstate` into the single owner of private resource publication and lookup. Migrate the existing daemon publisher and Go node reader together. Keep the CLI as the initial caller until PR 5. Move management data behind CLI-only reads; audit start, status, stop, setup, restart, cleanup and deletion. Preserve project configuration and credential data. Require a clean restart for legacy mixed records if necessary; never load them as a fallback.

- Resolve a validated alias under the shared private user root, independent of `locations.json`. Keep CLI-only naming restrictions in the CLI. Define case, reserved paths and filesystem collisions. Publish only a versioned resource endpoint, runtime secret and generation. Require a literal loopback address and valid port for discovery; the explicit container route is separate.
- Acquire an exclusive process-held name lock before replacing stale state. Use private, bounded, owner-checked records and directories, reject unsafe links and permissions, publish atomically and redact all diagnostics. Reuse existing private file and lock mechanisms after checking their platform guarantees. Fail closed where privacy cannot be established.
- Readers must reject stale or inconsistent publications, including a released lock and an old record during replacement. Define how readers validate the active generation without sending secrets to an abandoned port. Keep cleanup under ownership and prevent an old process from unlinking a successor. Never steal a live name based on elapsed time, PID or a failed health check.

**Acceptance:** real competing processes, unrelated aliases, killed publisher, stale record with a reused port, readers racing replacement, failed write and late cleanup. Exercise malformed, oversized, symlinked, permissive and wrong-owner state where supported. Verify that resource reads expose no control credential, control requests reject resource tokens, and embedded-style records cannot be administered as CLI daemons. A Windows cross-build alone does not verify filesystem privacy.

## PR 3 — Separate session and inbox owners from display names

**Dependencies:** 1. **Branch:** `fix/client-ownership`.

Derive collision-free, server-controlled owner keys for scoped clients and the shared local domain. Partition local inboxes by validated node label. Bind MCP sessions to authenticated ownership even without a node header; document sharing within the local domain. Preserve wire display names and connection tracking. Audit all event operations, including delivery leases, and every MCP session operation.

**Migration gate:** existing SQLite rows contain a bare owner. Design a transactional, versioned upgrade covering subscriptions and dependent deliveries. When provenance is ambiguous, keep the original data intact and require explicit attribution with a documented recovery path. Avoid silent reassignment, dropping queues or allowing both identities to claim old work.

**Acceptance:** use equal local and scoped names with overlapping grants. Verify cross-owner claim, finish, session reuse and termination fail while each owner's own work succeeds. Cover missing headers, two instances, restart, token rotation, revoked access and legacy fixtures with pending and leased work. Verify rollback, retry and unchanged producer metadata.

## PR 4 — Give named Go servers durable, isolated state

**Dependencies:** 2. **Branch:** `feat/named-server-state`.

Separate the public alias from storage selection. Preserve existing managed credential lookup and injected stores. Give named Go servers distinct durable event paths by default; honor explicit `SetEventStorePath` and CLI account/project paths. Keep `WithName` alone free of automatic access or publication. Specify unnamed behavior. Verify the namespace decision before any registration-time credential access as well as startup.

**Acceptance:** run two named servers at once and in succession. Show that credentials and events stay separate, a restarted server reopens its own state and a conflicting association fails safely. Test explicit overrides, CLI aliases differing from accounts, private-root changes and the existing global database. Provide an explicit path to reopen existing data; never copy a shared database into multiple namespaces or silently abandon it.

## PR 5 — Own same-user access in the Go server lifecycle

**Dependencies:** 2, 3, 4. **Branch:** `feat/same-user-access`.

Add the proposed option to `server.New`. Require a valid name for discovery, validate incompatible options before publication and keep scoped `AddClient` usable alongside it. Move secret generation and publication from the daemon into `Run`. Replace the manual local-token path and migrate its callers in this PR. Retain one implementation of broad access. Keep the public MCP tunnel exclusion in both configuration orders.

1. Reserve the alias, invalidate stale discovery, generate a fresh high-entropy credential, reject digest conflicts and retain only what is needed to authenticate and publish.
2. Bind loopback, initialize durable state and prepare serving. Publish only when requests can be accepted. `Ready` must imply successful discovery in this mode. Startup failures return through `Run` without false readiness.
3. On cancellation or failure withdraw publication, stop serving, close resources and release ownership in a defined order. Handle partial startup, cleanup errors and concurrent lookups. Keep management readiness and secrets separate.

**Acceptance:** launch independent Go binaries in a clean home without the CLI, definition files or manual secrets. Check discovery immediately after readiness, default denial, simultaneous scoped access, tunnel rejection, invalid options, double start, cancellation at each stage, failed storage/listener/publication and crash recovery. A fresh node succeeds after restart; an old token fails against the new listener. Test CLI and embedded publishers racing for one alias. Smoke-test retained CLI lifecycle operations through the shared path.

## PR 6 — Prove scoped access from an isolated application

**Dependencies:** 1. **Branch:** `test/isolated-scoped-client`. Can land before same-user mode.

Build a standalone Go consumer and a host-side test using `AddClient`, fake upstreams and short-lived synthetic credentials. Use the [existing container example](../../../examples/alpha/events.md) for networking guidance. Deliver only a read-only scoped secret and explicit endpoint. No host home, discovery root, upstream credentials, Docker socket, privileged mode or host network. Keep the server loopback-only. Document the tested route and platform limitations.

**Acceptance:** run a real container. Verify an allowed operation, denial on another resource and subject, spoofed labels, bad tokens, expiry and revocation. Check that named discovery fails inside the container and unauthorized attempts never reach upstreams. Inspect mounts and captured output for leakage. Provide a repeatable opt-in command and cleanup. A skipped Docker run leaves this gate open. PR 7 must rerun this exact fixture against a server with same-user mode enabled.

## PR 7 — Exercise the complete workflow and publish the Go guide

**Dependencies:** 5, 6. **Branch:** `test/go-embedding-workflow`.

Ship a runnable Go example and process-level regression suite. Keep commands and troubleshooting in the example README, contracts in the [SDK reference](../../sdk-reference/README.md), and trust and lifecycle guidance in [security](../../security.md), [server](../../server.md) and [node](../../node.md). Mark secondary interface status in relevant entry points. Update ownership instructions when boundaries change. Keep longer-term proposals in their topic guides. Archive this plan after all gates pass.

**Milestone acceptance:** record commands, platforms and observed results for each item. Earlier PR tests count where indicated; rerun them together.

- [x] Construct and run the server entirely in Go, with one same-user option and no CLI or `server.json` (5, 7).
- [x] Register resources, an auth profile and a trusted custom driver. Verify offline inspection and explicit setup with synthetic upstreams (7).
- [x] Launch independent applications by server name without project enrollment. Exercise HTTP, provider, native MCP session, harness configuration and durable event delivery (5, 7).
- [x] Run the isolated scoped worker concurrently with broad local clients. Prove allowed work succeeds, denied work fails and explicit credentials never fall back to discovery (1, 6, 7).
- [x] Preserve credentials, inboxes and queued work across graceful restart and crash. Rotate runtime secrets, recover stale names and reject conflicting publishers (2–5, 7).
- [x] Prove session and subscription separation and verify handlers are independent of authentication mechanism (1, 3).
- [x] Verify retained CLI consumers use shared core primitives and cannot control embedded servers. Record any retired behavior; secondary parity is not a release gate (2, 5).

## Common merge gate

Follow [project guidance](../../../AGENTS.md) and the architectural evolution and review workflows. Review the entire diff for competing owners and unintentional authority changes. Update affected documentation and tests in each PR. Use temporary homes and synthetic secrets; no real provider accounts are required.

Run `git diff --check`, repository formatting after code changes, `pnpm format:check`, `gofmt -l .` (empty), `go test ./...`, `go vet ./...`, `go build ./...`, `GOOS=windows GOARCH=amd64 go build ./...` and `staticcheck ./...` where available. Run race tests on touched packages and process tests for locking and lifecycle. Check local links, examples and affected SDK tests. Report missing platform coverage, skipped integrations and regressions explicitly.

**Deferred:** automated scoped key issuance, interactive consent, pairing, mTLS, remote execution, multi-server routing, generalized hooks, a public policy engine, new CLI or JSON features and additional SDKs. Keep authentication, resource authorization, discovery, registration and execution independently evolvable.
