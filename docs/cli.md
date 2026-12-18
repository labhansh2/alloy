# Alloy CLI

The experimental CLI manages a personal Alloy server on macOS or Linux. The CLI and `server.json` may lag the [Go embedding API](../server/README.md), which can build and run a server without either. It gives you one place to see what is configured, which services need login and which local programs are running. A Go or TypeScript program can use the same server without running the CLI for each request.

## From installation to the first connection

From the repository root, run the installer as your normal OS user. On a fresh setup it builds Alloy, creates and starts the `default` server and registers it for startup at sign-in. It leaves upstream login to you.

```sh
./scripts/install.sh
alloy
alloy default services
```

In a terminal, `alloy` opens a live overview. Expand a server to see providers, HTTP APIs, MCP connections, harness profiles and nodes. The catalog lists integrations Alloy knows about. A resource under a server is a specific configured connection. You can have two connections to the same provider, each with its own account.

For example, to add a separate OpenAI connection for work:

```sh
alloy default providers add openai --name work
alloy default login work
alloy default providers inspect work
```

The first command adds a declaration, the second sets up the managed key, and the third reads local state. A program now requests `work` by name. `ready` tells you the credential is available locally. An API can still deny a specific operation. A configured `verify` check tests one safe operation explicitly; browsing the overview never runs it.

For an existing installation, several servers or a deliberately empty configuration, see [installation choices](../cmd/alloy/README.md#installation-and-startup). The [command guide](../cmd/alloy/README.md) covers flags, noninteractive input and JSON output.

## What changes when you edit a server

The CLI writes a versioned `server.json`. The daemon keeps private identity, credentials and event data separately, so sharing the definition lets another user review or reproduce the configuration without receiving your accounts. The CLI administers its own daemons; it does not control embedded Go servers, even when their resources are discoverable by name.

Incremental commands apply a change by restarting a running daemon. A direct file edit remains pending until you apply it. This explains how a server can be running while the overview reports an invalid definition: the process is still serving a previously accepted revision. After a restart, reconnect clients with fresh runtime settings. See [validation and recovery](server.md#validation-and-application).

## Running a local program

A project can be created without a server. Attaching it records where it belongs; running it launches the command from `node.yaml` in the project directory. For example, given a project named `bronze`:

```sh
alloy node run bronze --server default
```

The command runs in the foreground with your OS privileges. The launcher supplies the server name and Alloy home. A program using the same-user binding has broad local authority, so review its code before running it. A running process, an observed handshake and a working connection are separate things. See [node lifecycles](node.md#lifecycle-and-execution-ownership) and [project commands](../cmd/alloy/README.md#local-node-projects-and-yaml-definitions).

## Proposed workflows

The following ideas are open for discussion. They extend the local workflows above.

### Composition and import

During install/setup, offer to discover skills and relevant nonsecret configuration from agents already installed on the device and import the user's approved selection into Alloy. Preview the source, selected items, and conflicts before changing anything; allow skipping import, and never silently copy credentials or overwrite existing setup. Detection, supported formats, storage, and translation between harnesses remain future design work.

Apply progressive disclosure to authoring as well as inspection: start a profile or agent-call node with a small set of choices and useful defaults, then expose model overrides, skill references, and advanced harness-specific options as needed. CLI-guided composition and direct YAML/options/config editing should describe the same choices, not competing models. Profiles remain composition today; full per-harness configuration coverage and [YAML agent-call nodes](node.md#proposed-yaml-agent-call-nodes) are proposals.

The implemented [definition and setup workflows](../cmd/alloy/README.md#resource-login-status-and-logout) do not include a generic resource-authoring wizard, `--login` aliases, automatic `.env.example` generation, native-format imports/exports, or executable extensions. Future adapters should support reviewed Claude-compatible MCP and Pi provider formats and power internal harness settings through the same translation layer. Runtime dialects are not a universal MCP configuration standard; unsupported transports/options must be reported, not silently dropped. Imports must never execute stdio commands or copy secrets into definitions.

Remote setup remains future work: identify the consuming host/profile, verify administrative permission, and provision authority securely. Remote callback forwarding, secret delivery, distributed hosts, callable agents, skills, gRPC, and server-side CLI access are not delivered by local JSON composition. See [architectural boundaries](architecture.md#architectural-boundaries) and [agent execution direction](server.md#callable-agent-execution).

### Scaffolding and discovery

Capability/schema discovery is not implemented. Future authoring can use an [authenticated discovery protocol](architecture.md#proposed-authenticated-discovery) to learn permitted resources/subjects and payload contracts before generating code. Discovery, repository access, grants, installation, and execution remain distinct.

### Editing and deployments

Keep source in user-owned version control. Agents may propose reviewed diffs; seeing a node or its events does not imply permission to read/edit its source or deploy it. See [source and deployment state](server.md#source-and-deployment-state).

### Server and node workflows

Background node stop/restart, managed environments, persistent external client registries, and live configuration reload remain open questions. Current foreground launches are not a promise of those features. SDK-authored servers remain first-class; running arbitrary server source would require explicit consent. See [node lifecycle ownership](node.md#lifecycle-and-execution-ownership) and the [implemented daemon lifecycle](../cmd/alloy/README.md#lifetime-and-deletion).

### Proposed interactive key issuance

Portable credential issuance is not implemented by `AddClient` or local project registration. A future workflow selects configured accounts/capabilities, reviews enforceable grants and lifetime, and deliberately hands a distinct revocable credential off through protected input/output. Provider-wide access must not be advertised as model-, operation-, or budget-limited. See [delegation policy](security.md#proposed-interactive-key-issuance-and-delegation).

### Pairing

Pairing is the proposed direction for connecting the system across machines. Its open design questions and security boundaries live in [Architecture](architecture.md#pairing-direction); this CLI has no pairing command.

### Diagnostics and maintenance

The CLI already runs explicit HTTP and provider verification. Richer diagnostics, automated rotation, backup and recovery, and release upgrades remain open. They must preserve [credential lifecycle boundaries](security.md#vault-and-key-lifecycle) and distinguish configured, observed, authenticated, and usable states. The implemented [per-user startup integration](../cmd/alloy/README.md#installation-and-startup) is not a release updater or system-wide boot daemon.
