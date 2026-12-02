# CLI

**Status: implemented local macOS/Linux CLI; future workflows are marked below.** Install from this checkout with `go install ./cmd/alloy`. The application and tests live in `cmd/alloy`; public SDK packages stay at the module root. See [SDK contracts](sdk.md) for implementation guarantees and [alpha examples](../examples/alpha/README.md) for application code.

## Responsibilities and interaction

The CLI separates project definitions, server registrations, running processes, connected sessions, and resource authentication. None of those alone proves application health. Creation, registration, authentication, and execution are deliberate, separate operations. The interface uses progressive disclosure: overview → group → named item → details. JSON output provides the same inspection data without terminal interaction.

## Implemented: personal local servers

### Overview and inspection

```sh
alloy                              # live overview when stdin/stdout are terminals
alloy list                         # static grouped server summary
alloy list --json
alloy electrum                     # focused overview; static outside a terminal
alloy electrum --details            # static server details
alloy electrum --details --json
```

First bare use or `alloy list` creates and starts one empty server on a fresh setup. Help, node commands, inspection of an unknown server, and invalid commands do not bootstrap a server. Deleting the last server preserves an initialization marker so listing does not recreate it. Stopped servers remain stopped when inspected or listed.

The Bubble Tea overview groups **Providers**, **MCP connections**, **Harness profiles**, and **Nodes** beneath each server. Resource groups initially show counts; expanding them reveals names, not profile options. Unattached known projects have their own group. Node rows distinguish tracked running processes from connected sessions and mark unregistered launches.

- Up/down (or j/k): select; Enter/right: expand or inspect an item; left: collapse or select its parent.
- `d`: selected item details; up/down scroll details; Escape closes them.
- `r`: refresh; `?`: help; `q` or Ctrl+C: leave the viewer, without stopping anything.
- Lightweight local status refreshes every two seconds without overlapping refreshes. Selection/expansion survive refresh. No credential refresh, OAuth, inference, or MCP calls occur merely from browsing.
- Narrow layouts truncate rows; static inspection commands expose complete values. `NO_COLOR` and `TERM=dumb` disable decorative color. Status also has text and symbols.

### Creation, names, and locations

```sh
alloy create                       # ~/.alloy/<name>
alloy create .                     # ./<name>
alloy create /path/to/project --name electrum
```

Server creation suggests names from the curated alloy list. **Tab: next name · Enter: accept · type your own name**; Shift+Tab cycles backward and Tab does not replace typed input. Suggestions normalize to lowercase path-safe names, including `Shakudō` → `shakudo`. Custom names need not describe an alloy: they allow 1–63 ASCII letters, digits, hyphens or underscores, starting with a letter/digit. Command names and storage names are reserved for new servers. An existing server that conflicts with a new command remains explicitly addressable with `alloy server <name> ...`.

`create [path]` selects a parent directory, not a server name. Explicit locations create `<path>/<name>/` directly, without another `.alloy` layer. Existing parent contents and permissions are unchanged. Each server directory includes `.gitignore` containing `*`. With no path, state lives under `~/.alloy/<name>`; `ALLOY_HOME` overrides the root. A private `locations.json` records custom locations so names work from anywhere. Names are unique across registered locations. This is local configuration, not network discovery.

Canceling the naming prompt creates no new project/server directories or locks. Existing nonempty directories and servers are not removed as cancellation cleanup.

### Lifetime and deletion

```sh
alloy electrum start
alloy electrum stop
alloy electrum status
alloy electrum delete               # defaults to keeping it; shows data loss
alloy electrum delete --yes         # explicit noninteractive approval
```

The detached server uses private `server.json`, a runtime binding, daemon lock, `server.log`, and `events.sqlite`. Lifecycle control uses a separately authenticated loopback listener, not an assumed saved PID. Stop does not signal a potentially reused PID. Each start mints a fresh local credential, so existing SDK bindings must be recreated after restart.

This is detached execution, not launchd/systemd installation, boot persistence, supervision, or automatic recovery. Windows managed servers remain unsupported until user-private ACL handling exists.

Confirmed deletion stops the server, removes its saved credentials and recognized state files, removes its empty directory, and unregisters its location. It does not revoke upstream tokens, delete parent directories, or traverse node project paths. Unexpected files, subdirectories, and symlinks cause refusal rather than recursive deletion. Credential-store failures leave recoverable configuration intact.

### Local node projects and YAML definitions

```sh
alloy node create                   # metal-name prompt; ~/.alloy/nodes/<name>
alloy node create --name watch-deployment
alloy node create ./bronze
alloy node create ./examples/ --name bronze --sdk /path/to/alloy
alloy node list                     # all known projects, attachments, instances
alloy node list --server electrum
alloy node inspect bronze --details
alloy node inspect ./bronze --json
```

Pathless creation uses `<ALLOY_HOME>/nodes/<name>`, suggesting metal names such as iron, copper, silver, or titanium. The interactive prompt supports the same Tab/Enter/custom-name behavior as server creation. These are suggestions, not identity rules: informative names such as `watch-deployment` are equally supported. Noninteractive creation chooses an available metal suggestion unless `--name` is supplied. Existing destinations are never overwritten.

A new explicit path names the exact project directory; an existing directory acts as a parent only with `--name`. An existing project containing `node.yaml` should be registered with `node add`, not scaffolded over. Creation writes `main.go`, `go.mod`, `README.md`, and:

```yaml
name: bronze
run:
  command: ["go", "run", "."]
```

The bounded single-document YAML supports a string `name` and optional `run.command` argument list, not server bindings, secrets, or grants. Unknown/duplicate fields, non-string arguments, invalid names, symlink definitions, oversized files, empty commands, and NUL arguments are rejected. Name-only definitions remain valid for registration/SDK use but cannot be run by the CLI. `node.LoadDefinition` reads metadata without connecting or executing anything.

Both explicit-path and pathless creation enter the canonical path into the private local `nodes.json` index, **without registering it on a server**. Explicit registration and successful launches also index projects. Listing merges this index with server registrations and tracked launches; it does not scan arbitrary filesystem directories. Missing/invalid definitions remain visible. Different projects may share a display name; use a path or an interactive selection to disambiguate.

```sh
alloy electrum node add ./bronze
alloy teralith node add ./bronze     # same portable project, another binding
alloy electrum node remove bronze
```

Registration stores name/path metadata in the selected server's `server.json`, works while stopped, changes no source, and grants no new authority. Re-adding the same name/path is idempotent; conflicting names or paths within a server are rejected. Remove unregisters only; it neither deletes source nor stops processes. The local project index remains, making the now-unattached project discoverable. Keep source outside private server-state directories.

The SDK remains a local Go module (`alloy`), so scaffolds use a validated local checkout through a `go.mod` replacement. `--sdk` selects it explicitly when current-directory or development-build source discovery cannot locate it. Creation downloads no dependencies and runs no code. Prepare dependencies explicitly with `go mod tidy`; update the replacement if the checkout moves.

### Foreground node execution

```sh
alloy node run bronze
alloy node run ./bronze
alloy node run bronze --server electrum
```

The CLI first resolves a canonical project, then selects a server:

1. Explicit `--server` wins and does not register the project.
2. Exactly one project registration selects that server.
3. An unattached project uses the sole configured server, without writing a registration.
4. Several candidates require interactive selection or `--server` in automation. A same-name project ambiguity requires a project path or interactive selection.

With no servers, report how to create one; do not bootstrap during a run. A selected stopped/unreachable server fails with start instructions, not an implicit start. Filesystem paths are resolved without executing them. Existing `alloy <server> node create/run/...` commands remain supported for explicit workflows.

`run` reloads the definition, validates its name/path, checks reachability, and launches `run.command` in the project directory. Arguments are literal, without implicit shell expansion; an explicitly declared shell is still trusted executable code. The launcher supplies `ALLOY_SERVER_NAME` and absolute `ALLOY_HOME`, replacing inherited values and removing inherited `ALLOY_SERVER_URL`/`ALLOY_CLIENT_TOKEN`. Programs must consume this binding themselves; generated Go programs do, or accept an explicit `-server`. Definitions and generated source do not hard-code a server.

Commands run as the invoking OS user with other environment variables inherited, not in a sandbox. Runs stream stdout/stderr, accept piped/file stdin, and have no PTY/interactive job-control support. `--json` is rejected for run. Ctrl+C/termination sends SIGTERM to the command's process group, followed by forced termination after five seconds if necessary. Startup/nonzero-exit errors are reported. There is no dependency installer, background `node stop`, supervision, or auto-restart; the declared command itself may build/download normally.

Private `<ALLOY_HOME>/.node-runs/` records hold launch metadata under per-run leases. Listing observes those leases, not arbitrary saved PID existence. Exit/cancellation/failure removes records; crashed-launcher leftovers do not count as running. Losing the launcher does not prove orphaned children stopped. Records are scoped to server account namespaces, so server name reuse does not attach old launches to replacement servers. There is no retroactive attachment to older launchers, recent-request tracking, or inferred heartbeat.

Global `node list` shows each project's server registrations and each running instance's selected server. An unattached project may have a running, explicitly selected instance. `node inspect` and detailed global listing add per-server session observations matched by declared node name, explicitly not verified project identity; unreachable servers report unknown presence. Server-local `node list` retains separate `process`, `processes`, `live`, and `sessions` fields. `process: unobserved` is not proof of stopped code; `live: false` means no observed handshake, while `live: null` means server reachability is unknown. Names group observations for display, not verified project/process identity.

### Same-user authority and local nodes

Every process running as the same OS user is trusted to administer CLI-managed servers and consume their configured providers, MCP connections, harness profiles, and event subjects. No per-project client registration or grants are needed:

```go
n, err := node.New(node.Config{Name: "worker", ServerName: "electrum"})
```

`ServerName` resolves a private `0600` binding beneath `0700` directories and cannot be combined with explicit URL/token fields. Other users are not authorized just by reaching loopback. Do not export/mount these full-access credentials into containers, other users' environments, or remote hosts. Administrators and compromised same-user programs are outside this boundary. SDK-authored servers retain scoped `AddClient` authorization unless they explicitly enable local access. Full-access mode cannot coexist with public MCP tunneling. Node names separate event inboxes, not authority between trusted same-user processes.

### Resource login, status, and logout

```sh
alloy electrum resources
alloy electrum providers
alloy electrum providers inspect openai
alloy electrum mcps inspect notion
alloy electrum harness-profiles inspect notes
alloy electrum resources --details --json
alloy electrum services
alloy electrum login openai --method browser
alloy electrum login openai --method token
alloy electrum login all
alloy electrum logout notion
```

`providers`, `mcps`, and `harness-profiles` without a subcommand mean `list`. `inspect <name>` shows safe item details; `list --details` expands entries. `resources` groups the configured categories; server-level `--details` expands resource names, not every profile's options. Harness inspection shows type/options/dependencies and missing-dependency problems without resolving credentials or launching a harness. Provider/MCP inspection shows catalog endpoints and configured defaults, not a live probe or tool inventory. Authentication is reported as **not checked** or **signed out** during read-only inspection; the saved authentication method is not read by the viewer.

The initial catalog is OpenAI (browser/API key), Notion hosted MCP (browser OAuth), Gemini, and Anthropic (API keys). CLI profiles have distinct credential namespaces and do not inherit OpenAI environment fallback. Credential persistence is encrypted with OS-keyring protection; there is no plaintext fallback. Generic resource authoring, arbitrary named account connections, and a profile editor remain separate future work; existing `harness_profiles` configuration can be edited while the server is stopped.

`services` retains the explicit credential-check view: not configured, signed out, credentials available, or authentication needs attention. Checks may refresh managed authentication but do not prove model entitlement or inference/MCP readiness. Ordinary listing never opens a browser. Authentication failures do not prevent an otherwise empty personal daemon from starting.

`login all` attempts **all configured services on that server**, sequentially. It never adds unrelated catalog entries. Individual failures do not prevent later attempts; cancellation stops the sequence and reports remaining services as canceled. Successful credential changes are applied together with at most one server restart. Partial failures return a nonzero exit status with per-resource results. An empty configured set returns guidance without opening a browser.

For single-service noninteractive API-key setup use `ALLOY_LOGIN_TOKEN_FILE` pointing to a private `0600` file. Batch login deliberately does not reuse that file across services: use independent `ALLOY_LOGIN_TOKEN_FILE_OPENAI`, `ALLOY_LOGIN_TOKEN_FILE_GEMINI`, and `ALLOY_LOGIN_TOKEN_FILE_ANTHROPIC` files with `login all --method token`. Browser login remains an explicit human interaction. Never pass secret values as arguments.

Login reloads running server registrations. Logout stops the daemon, removes that service's saved credential, records signed-out state, and restarts it if previously running. Definitions and dependent profiles remain. These operations interrupt sessions/streams; durable events remain. Logout is local removal, not upstream revocation, and cannot undo already admitted work. Deletion failure leaves the server stopped for recovery.

### JSON and automation

All JSON commands return one versioned document:

```json
{
  "schema_version": 1,
  "kind": "node.list",
  "data": [],
  "warnings": []
}
```

This replaces the earlier raw-array/raw-object format. JSON mode never launches terminal prompts or the live overview. Non-TTY text uses static grouped output; explicit arguments resolve all selection ambiguities. Standard failures return `kind: "error"` with `error.code` and `error.message`, including `server_not_found`, `server_unreachable`, `server_selection_required`, `node_not_found`, `node_reference_ambiguous`, and `definition_invalid`. Batch-login partial failures instead return their single result document (`data.ok: false`) and nonzero exit status. JSON contains no runtime credentials. Known sensitive keys, credential-like strings, endpoint user-info/query values, and sensitive launch flags are redacted; secrets should never be authored into metadata or command strings in the first place.

## Proposed scaffolding and discovery

Capability/schema discovery is not implemented. Future authoring can use an [authenticated discovery protocol](architecture.md#proposed-authenticated-discovery) to learn permitted resources/subjects and payload contracts before generating code. Discovery, repository access, grants, installation, and execution remain distinct.

## Proposed editing and deployments

Keep source in user-owned version control. Agents may propose reviewed diffs; seeing a node or its events does not imply permission to read/edit its source or deploy it. See [runtime version boundaries](runtime.md#proposed-source-deployments-and-runtime-state).

## Proposed server and node workflows

Background node stop/restart, approved runners, managed environments, generic resource authoring, persistent external client registries, and live configuration reload remain future slices. Current foreground launches are not a promise of those features. SDK-authored servers remain first-class; running arbitrary server source would require explicit consent. See [process roles](runtime.md#background-server-and-helper-processes).

## Proposed interactive key issuance

Portable credential issuance is not implemented by `AddClient` or local project registration. A future workflow selects configured accounts/capabilities, reviews enforceable grants and lifetime, and deliberately hands a distinct revocable credential off through protected input/output. Provider-wide access must not be advertised as model-, operation-, or budget-limited. See [delegation policy](security.md#proposed-interactive-key-issuance-and-delegation).

## Proposed SSH-assisted machine authorization

Provisioning would SSH **into the target being authorized**, verify both SSH identity and server-side delegation authority, and arrange an independent target helper identity—not copy primary-machine/upstream credentials. The target would connect directly to the original server by default; the provisioning machine may then go offline. Enrollment, verified remote transport, and helper packaging remain unimplemented. See [runtime enrollment](runtime.md#proposed-ssh-assisted-helper-enrollment).

## Proposed diagnostics and maintenance

Explicit upstream tests, richer doctor/log/event inspection, credential rotation, backup/restore, upgrade/migration, and service-manager integration remain operational work. They must preserve [credential lifecycle boundaries](security.md#vault-and-key-lifecycle) and distinguish configured, observed, authenticated, and usable states.
