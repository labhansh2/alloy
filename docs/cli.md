# CLI

**Status: proposed interface, not an implemented Alloy CLI.** Command names and flags below are illustrative. The current Go SDK and alpha examples run using ordinary Go tools; the examples' `-login` and `-server` flags are application flags, not Alloy commands. See [current SDK contracts](sdk.md) and the [alpha workflow](../examples/alpha/README.md).

This document owns command-line workflows and interaction proposals. [Server authoring](server.md) describes composition, [runtime](runtime.md) describes processes/helpers and provisioning behavior, and [security](security.md) defines authority and credential boundaries. The CLI must use those same boundaries, not create a privileged bypass.

## Responsibilities and interaction

- Help users and their existing agents configure, start, inspect, and stop Alloy instances and deliberately assigned workloads.
- Keep configured profiles, locally running processes, and reachable remote servers distinct. Listing profiles is not global discovery or proof of liveness.
- Offer interactive selection/confirmation for humans and structured output, stable errors, and explicit noninteractive approval behavior for automation. Exact schemas and flags remain open.
- Show the selected server/account, execution host, requested grants, and installation or configuration changes before sensitive actions.
- Never put secrets in arguments, URLs, source files, normal output logs, or shell history. Use protected input/output paths; deliberately revealing a newly issued credential once is a separate action.
- Complement the SDK and Alloy MCP interface. Their exact operation overlap, packaging, and administrative APIs remain undecided.

## Proposed first CLI: local client bindings

The alpha examples currently map separate environment tokens to grants in Go. The [co-located event demo](../examples/alpha/events.md#run-two-nodes-in-the-server-process) can generate its bindings in memory because the server owns those nodes' lifetime. For standalone nodes, give operators a file-backed client registry before building remote enrollment or a discovery UI.

The first useful command could be `alloy client add`: select a local server configuration, review the client name and exact provider, MCP, profile, and event grants, and create a random token. The server would load the registry at startup through the same validation as `AddClient`. Client names should stay stable across token rotation so durable subscriptions retain their owner. Keep the server-side token hash separate from the node's protected credential; neither normal listing nor inspection should show the token.

First acceptance case: add a standalone publisher and subscriber with distinct subject grants, restart the local server, and launch both nodes using their assigned credentials without editing Go. Verify that an undeclared subject is rejected and that rotating the subscriber's token preserves its inbox. An authenticated admin API, live reload, and remote enrollment can follow independently.

## Proposed scaffolding and discovery

The first useful workflow is for a person or their existing agent to connect to an Alloy server, discover a capability it can use, and scaffold a local node that uses it. Start with ordinary Go projects and a read-only client of the [proposed discovery protocol](architecture.md#proposed-authenticated-discovery). Local scaffolding can work without a server; scaffolding that uses a known subject can use its discovered contract. Neither action registers the project, grants access, installs dependencies, runs code, or deploys it.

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

These commands sketch responsibilities, not a selected mandatory YAML layout or launch mode:

1. Initialization prepares configuration; it must not silently expose a listener or run repository code.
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
