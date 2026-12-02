# CLI

**Status: initial local CLI implemented; broader workflows below remain proposals.** Build/install with `go install ./cmd/alloy`. The executable, command behavior, and managed-server composition live in `cmd/alloy`. Public SDK packages remain at the module root. See [current SDK contracts](sdk.md) and the [alpha workflow](../examples/alpha/README.md).

This document owns command-line workflows and interaction proposals. [Server authoring](server.md) describes composition, [runtime](runtime.md) describes processes/helpers and provisioning behavior, and [security](security.md) defines authority and credential boundaries. The CLI must use those same boundaries, not create a privileged bypass.

## Responsibilities and interaction

- Help users and their existing agents configure, start, inspect, and stop Alloy instances and deliberately assigned workloads.
- Keep configured profiles, locally running processes, and reachable remote servers distinct. Listing profiles is not global discovery or proof of liveness.
- Offer interactive selection/confirmation for humans and structured output, stable errors, and explicit noninteractive approval behavior for automation. Exact schemas and flags remain open.
- Show the selected server/account, execution host, requested grants, and installation or configuration changes before sensitive actions.
- Never put secrets in arguments, URLs, source files, normal output logs, or shell history. Use protected input/output paths; deliberately revealing a newly issued credential once is a separate action.
- Complement the SDK and Alloy MCP interface. Their exact operation overlap, packaging, and administrative APIs remain undecided.

## Implemented: personal local servers

```sh
alloy                          # first use creates/starts a server, then lists
alloy list --json               # configured servers with observed live status
alloy create                   # default location: ~/.alloy/<name>
alloy create .                 # current directory: ./<name>
alloy create /path/to/project   # another project location
alloy create --name teralith    # explicit name, suitable for setup agents
alloy create . --name teralith  # explicit location and name
alloy teralith stop             # graceful shutdown, retaining configuration
alloy teralith start
alloy teralith status
alloy teralith delete           # confirmation includes directory and data loss
alloy teralith delete --yes     # explicit noninteractive approval
alloy teralith node list --json # projects, CLI-run processes, and observed sessions
alloy teralith login            # interactive resource multi-selection
alloy teralith login openai --method browser
alloy teralith login openai --method token
alloy teralith login notion
alloy teralith login gemini     # hidden API-key input
alloy teralith services --json
alloy teralith logout notion
```

The first bare invocation or `alloy list` creates and starts one empty server on a fresh setup. Help and invalid commands do not create a server. An initialization marker prevents listing from recreating a server after the user deletes their last one; use `create` to add another. Existing stopped servers are not automatically restarted by listing. Creation suggests a randomly selected alloy name from the curated historical/fictional list; users can override it. **Tab: next name · Enter: accept** appears in the naming prompt; Shift+Tab goes backward. Typing a custom name overrides the shadow suggestion, and Tab never overwrites typed input. Suggested path names are lowercase, space-separated names become hyphenated, and `Shakudō` becomes `shakudo`. Custom names allow 1–63 ASCII letters, digits, hyphens and underscores, starting with a letter/digit; CLI command names are reserved.

State lives under `~/.alloy/<name>` (`ALLOY_HOME` overrides the root): private `server.json`, private runtime binding, daemon lock, `server.log`, and `events.sqlite`. A detached copy of the executable runs the SDK server and a separate authenticated loopback control listener. Status probes the authenticated instance, not a saved PID or configuration entry. Stop never signals a potentially reused PID. A stopped/crashed daemon can be started explicitly. This is currently **macOS/Linux background execution**, not launchd/systemd installation, boot persistence, supervision, or automatic crash recovery. Windows managed-server support is rejected until user-private ACLs are implemented.

`create [path]` selects a parent directory: `.` means here, and relative/absolute paths are accepted, including paths not yet created. Explicit paths create a private server directory directly at `<path>/<name>/`, without an extra `.alloy` layer. Existing project files and permissions are not changed. Each new server directory includes a `.gitignore` containing `*` to keep credentials and runtime files out of ordinary Git staging. Without a path, state defaults to `~/.alloy/<name>/`. Use `--name` for an explicit name; a positional argument selects the location, not the name. A private `locations.json` in the normal Alloy root records custom locations, so listing, start/stop, resource authentication, and `node.Config.ServerName` still work from anywhere. Names are unique across all registered locations. List/status output includes the state directory. This registry is local configuration, not network discovery. Existing previously registered locations continue working unchanged.

Creation does not create directories or lock files until the naming prompt is accepted. Canceling leaves no new server, parent directory, or default `.alloy` directory behind; an existing empty default root is removed nonrecursively. Nonempty directories and existing servers are never cleaned up as part of cancellation.

`alloy <name> delete` defaults to keeping the server and prompts with its exact directory and the loss of event history, logs, and saved credentials. Noninteractive use requires `--yes`. Confirmed deletion stops the daemon, removes that server's saved account credentials, deletes only recognized server-state files, removes its now-empty directory, and unregisters its custom location. It does not revoke upstream tokens or delete parent directories. Unexpected files, subdirectories, and symlinks cause refusal rather than recursive deletion. Credential-store failures leave the server stopped with its configuration intact for recovery.

Interactive prompts use Huh/Bubble Tea and Lip Gloss. Noninteractive commands use explicit arguments and `--json`; status also includes textual `live`/`stopped` labels, not just color. JSON output never contains runtime credentials. Resource login without a resource opens a multi-select form only in a TTY; explicit OAuth/browser login remains a human action.

### Same-user authority and local nodes

Every process running as the same OS user is trusted to administer that user's CLI-managed servers and consume all their registered providers, MCP connections, harness profiles, and event subjects. No manual client registration or directory-specific grants are required:

```go
n, err := node.New(node.Config{Name: "notes-worker", ServerName: "teralith"})
```

`ServerName` reads the protected local runtime binding; it cannot be combined with `ServerURL` or `ClientToken`. The daemon mints a fresh full-access local credential each start, held beneath private `0700` directories in a `0600` file. Other users are not authorized merely because they can reach loopback. Do not copy or mount these credentials into containers, other users' environments, or remote machines. OS administrators and compromised same-user processes are outside this boundary. Existing node objects/connections must be recreated after server restart.

Full-access mode is explicit through `Server.EnableLocalAccess`; ordinary SDK servers keep the existing scoped `AddClient` model. Full-access mode and public MCP tunneling cannot be combined. Scoped external key issuance, remote enrollment, runners, connected servers, and resource discovery remain future work.

`node list` distinguishes registered project definitions, CLI-launched processes, and connected handshake sessions. A project launched by `node run` shows **process running** even without `Node.Run`; it may independently show **no observed session**. An independently launched application making provider/MCP/event calls without `Node.Run` has neither a CLI process record nor an observed handshake; that does not prove it is stopped. Unregistered SDK consumers can still connect and use their existing authority. Names are descriptive, may repeat in live sessions, and do not authorize access or prove a session came from a registered project. Same-user event inbox ownership uses the node's declared name, so use distinct stable names for independent inboxes. This is not isolation between processes of one user.

### Local node projects and YAML definitions

```sh
alloy teralith node create ./notes-worker
alloy teralith node create ./examples/ --name notes-worker
alloy teralith node create ./worker --name notes-worker --sdk /path/to/alloy
alloy teralith node add ./existing-node
alloy teralith node list --json
alloy teralith node run notes-worker
alloy teralith node remove notes-worker
```

`create` scaffolds a new ordinary Go project with `main.go`, `go.mod`, `README.md`, and a project-local `node.yaml`. A new path names the exact destination. If the path already exists as a directory, `--name` is required and the scaffold is created as a child `<path>/<name>`; this does not overwrite existing parent contents. If the existing directory already contains `node.yaml`, use `add` instead. The YAML contains a name and optional launch metadata, never a server binding:

```yaml
name: notes-worker
run:
  command: ["go", "run", "."]
```

The name defaults to the destination directory's basename; `--name` overrides it. YAML is bounded to 16 KiB, must contain one document, and rejects unknown fields, duplicate fields, non-string names or command arguments, symlink manifests, and invalid SDK names. `run.command` must be a nonempty argument list with a nonempty executable. Name-only definitions remain valid for registration and SDK use but cannot be launched by the CLI. The generated program calls `node.LoadDefinition` at startup and selects its server through `-server` or `ALLOY_SERVER_NAME`; neither has a baked-in server default. Definitions are metadata, not permission to execute code.

The SDK is still a local Go module named `alloy`, not a published import path. Scaffolds use a `go.mod` replacement pointing at a validated local checkout, discovered from the current directory or retained source metadata in a development CLI build. `--sdk` explicitly selects the checkout when auto-detection is unavailable. Creation installs no dependencies and executes no code. Prepare the scaffold explicitly with `go mod tidy` inside its directory. Move/update the replacement if the SDK checkout moves.

`add` reads an existing project's `node.yaml` and records its canonical absolute path without changing any project files. Re-adding the same name/path is idempotent; conflicting names or paths are rejected within a server. A renamed YAML definition must be explicitly unregistered and re-added. `create` refuses existing destinations rather than overwriting source. Both commands persist registrations in the selected server's `server.json` under `nodes`, each with `name` and `directory`. They work while the server is stopped and do not restart it or change resource grants.

`list --json` returns an object with `server`, `reachable`, and `nodes`. Each entry separates `registered`, `directory`, definition status, `process`, tracked `processes`, `live`, and observed `sessions`. `process` is `running` when the CLI observes an owned launch, otherwise `unobserved` (not proven stopped). Each process records its launched PID, launcher PID, project directory, start time, server, and server account namespace; multiple launches remain separate records. `live` still describes handshake presence only: `false` means no observed session and `null` means the server is unreachable. Local process evidence remains available when the server is stopped. Missing, invalid, and renamed definitions remain visible for repair; they are not automatically removed. Running projects remain visible after unregistration. Sessions and launches are grouped by name for display, not verified as the same process. This is local observation, not network/resource discovery or a readiness check.

`remove` drops only the registration. It neither deletes source nor stops a process or revokes same-user access. Deleting the server also leaves registered project directories untouched. Keep source projects outside the server's private state directory so they do not obstruct its safe deletion.

### Foreground node execution

`alloy <server> node run <name>` reloads the registered project's definition, checks its name and canonical directory, verifies that the server is reachable, and executes `run.command` in that project directory. Review project code and YAML before running: this executes with your OS user's privileges, not in a sandbox. Arguments are passed literally without implicit shell expansion, interpolation, or shell operators. A shell can still be explicitly named and is equally trusted code.

The CLI supplies `ALLOY_SERVER_NAME` and an absolute `ALLOY_HOME` at launch, replacing inherited values and removing inherited `ALLOY_SERVER_URL`/`ALLOY_CLIENT_TOKEN`. Programs must consume the selected binding (the generated Go program does); the CLI cannot force arbitrary programs to connect or prove their identity. The same unchanged project can be registered and run on multiple servers. Other environment variables are inherited, so this is not secret isolation.

Runs stream stdout/stderr and inherit stdin without a PTY or interactive terminal job control; this first slice targets noninteractive node processes, with piped/file input supported. `--json` is rejected. Ctrl+C or termination sends SIGTERM to the child process group; after five seconds, a still-running group is forcibly killed. Startup and nonzero exit failures are reported. The CLI does not hold a server-operation lock for the process lifetime. It does not start a stopped server, install dependencies separately, supervise/restart a process, or implement background `node stop`. The declared command itself may build or download dependencies (for example, `go run` uses normal Go behavior). Ordinary SDK applications can still launch themselves with their own tools.

The foreground launcher holds a per-run file lease for the command lifetime, with private records under `<ALLOY_HOME>/.node-runs/`. Normal exit, cancellation, or launch failure removes its record. Crashing the launcher releases its lease; leftover files do not count as running, even if their saved PID happens to exist. PIDs are informational and never probed or signaled by listing. Loss of the launcher means process tracking is no longer available; it does not prove any orphaned children stopped. Records are scoped to the server's account namespace so deleting/recreating a server under the same name does not claim old processes. There is no automatic attachment to already-running CLI invocations, recent-request activity tracking, or heartbeat inference.

### Resource login, status, and logout

The initial catalog includes OpenAI (browser or API-key login), Notion hosted MCP (browser OAuth), Gemini, and Anthropic (API keys). Each managed server has a unique saved credential namespace. Environment keys are not inherited as OpenAI fallback. API keys and OAuth records use the existing encrypted OS-keyring-backed stores; keyring failure has no plaintext fallback. For noninteractive API-key setup, set `ALLOY_LOGIN_TOKEN_FILE` to a private `0600` file, then invoke `login gemini`, `login anthropic`, or `login openai --method token`. Secret values must never be arguments.

`services` distinguishes not-configured, signed-out, credentials-available, and authentication-needs-attention states. A successful credential check is not proof of upstream entitlement or service readiness. Listing never opens a browser. Expired credentials do not prevent the personal daemon from starting; requests to the affected resource fail until explicit reauthentication.

Login changes restart a running server to reload registrations. Logout stops it first, deletes the selected account's saved credential, marks the resource signed out, and restarts it if previously running. Definitions remain in place, including dependent harness profiles. These restarts interrupt node sessions and native streams; durable events remain stored. Logout is local credential removal, **not upstream revocation**; already admitted external work cannot be undone. If credential deletion fails, the server remains stopped and the command reports failure.

`server.json` also accepts `harness_profiles`, a map of names to SDK `harness.Profile` values; referenced resources must be configured. Edit configuration while stopped and start explicitly. There is no profile editor, generic resource declaration command, or live configuration reload yet.

## Proposed scaffolding and discovery

The broader future workflow is for a person or their existing agent to discover a capability and scaffold a local node that uses its contract through a read-only client of the [proposed discovery protocol](architecture.md#proposed-authenticated-discovery). The implemented commands above already scaffold/register ordinary local projects, without discovery, grants, dependency installation, execution, or deployment. Future discovery-aware authoring must keep those actions explicit.

Use progressive disclosure: top-level help introduces the main command groups, command help explains scope and prerequisites, and list output gives short summaries with names to inspect. An inspect command reveals the relevant permissions, schema/example, or runtime status. Offer machine-readable output and actionable errors so agents can discover capabilities without reading a full manual or interpreting terminal formatting.

```sh
alloy --help
alloy node --help
alloy node init note-watcher
alloy node list --server home
alloy node inspect note-watcher --server home --json
alloy resource list --server home --kind provider
alloy event inspect note.updated.v1 --server home --json
```

These names are examples. The selected server and credential determine visibility. Distinguish declared definitions, observed instances, and durable subscriptions; list and inspect must show what the server knows, including when liveness or a source revision is unknown. First acceptance case: given a URL and credential, a user or agent discovers an allowed event, inspects its payload contract, and creates a local Go node that can send it using its own approved credential.

## Proposed editing and deployments

Keep source in user-owned version control. Later, an agent with repository access could edit a working checkout and propose a diff for review. Discovering a node or receiving its events should not imply access to its source, permission to edit it, or authority to deploy it. Local edits, review, and deployment are separate actions. See [source, deployments, and runtime state](runtime.md#proposed-source-deployments-and-runtime-state) for local and hosted instances.

## Proposed server and node workflows

These broader lifecycle and administration workflows build on the first slice; they are not prerequisites for scaffolding or inspection.

```sh
alloy server init --name home
alloy server start --config alloy.yaml
alloy server list
alloy server status home
alloy server stop home
alloy node add .agents/nodes/watch --server home
alloy node list --server home
alloy node run watch --server home
alloy resource add github deploy-api --server home
alloy secrets put github-token --server home
```

These commands sketch future responsibilities, not a selected mandatory YAML layout. The implemented CLI-managed first-use startup above supersedes the older initialization/background-service sketches for personal local servers:

1. Explicit authoring/scaffolding should not run repository code; the stock CLI's first-use invocation intentionally starts its own local server.
2. SDK-authored servers are first-class. Starting Go source could be a convenience, but needs a toolchain and explicit consent to execute that code. A stock declarative executable remains an option, not the chosen default.
3. Start/status/stop must identify the actual instance/process, not assume a source filename identifies a running server. Foreground/background operation and supervision remain to be designed; see [background processes](runtime.md#background-server-and-helper-processes).
4. Node registration reviews the definition and requested capabilities. It is separate from grants, dependency installation, enrollment, and execution. `.agents/nodes/` and manifests are optional conventions.
5. Running a node is explicit and host-specific. A path on the server need not exist on another machine. Resources or secrets must not imply a generic unrestricted shell or automatic credential export.
6. Login/setup is explicit; ordinary startup should reuse configured credentials or report reauthentication needs rather than unexpectedly opening a browser.

The example secret command would prompt securely or accept protected input, never a secret argument. The example GitHub resource does not establish an implemented GitHub integration.

## Proposed interactive key issuance

`alloy key-gen` would issue portable Alloy credentials for a worker, GitHub Actions job, or another independently configured consumer:

```text
$ alloy key-gen
Select configured connections:
  [x] openai-personal
  [ ] github-work
  [ ] aws-dev
```

The intended interaction is:

1. Select/authenticate to the authoritative server and verify permission to issue the requested grants.
2. Select configured accounts/capabilities, not just provider brands. GitHub/AWS require separately implemented integrations.
3. Review the actual enforceable grants, credential name, and lifetime before confirming. Provider-wide grants must not be presented as inference-only, model-limited, or budget-limited access.
4. Generate a distinct credential and deliberately reveal the secret once through a protected handoff. CI users would save it in a CI secret store, not workflow source.
5. Offer metadata listing and independent revocation without redisplaying secrets.

The current `AddClient` API only registers operator-supplied tokens before server startup; it does not implement this workflow. Exact key/job lifetime, one-off semantics, naming, output, renewal, and issuance protocol remain open. See [delegation policy](security.md#proposed-interactive-key-issuance-and-delegation).

## Proposed SSH-assisted machine authorization

The CLI could authorize a target machine by arranging a helper instead of requiring manual credential setup. Exact command syntax is open.

1. Select the original server, SSH target, configured capabilities/accounts, and grants.
2. Verify delegation authority independently of SSH access; confirm the target identity and proposed installation or changes to an existing helper.
3. SSH **into the target being authorized**, provision/configure its helper, and arrange enrollment under a distinct target identity. Do not copy the primary machine's credential or upstream secrets.
4. Report the enrolled identity, approved access, connection mode, and setup errors without leaking credentials. Partial-failure recovery still needs design.

**Direct target-to-original-server connectivity is the planned default.** The provisioning machine can be the server host or another authorized primary machine; after setup it may go offline. Routing through the primary machine may be an explicit optional choice with its availability/trust implications shown, not a silent fallback.

The [runtime enrollment flow](runtime.md#proposed-ssh-assisted-helper-enrollment) owns process/network behavior; [security](security.md#proposed-interactive-key-issuance-and-delegation) owns issuance and delegation policy. SSH implementation, helper packaging, enrollment exchanges, and remote TLS are not implemented or selected by this command sketch.

## Proposed diagnostics and maintenance

Status/doctor-style operations should explain what is configured, running, reachable, authenticated, and permitted as distinct states. Surface expired credentials, unavailable helpers/upstreams, incompatible integrations, and wrong execution locations without exposing secret values or payloads.

Upgrade, backup/restore, logout/deletion, and credential rotation interfaces remain open. They must respect [runtime state/version boundaries](runtime.md#other-packaging-proposals) and [credential lifecycle requirements](security.md#vault-and-key-lifecycle); listing these workflows is not a claim that the tools exist.
