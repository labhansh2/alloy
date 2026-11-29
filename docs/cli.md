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

## Proposed server and node workflows

```sh
alloy server init --name home
alloy server start --config alloy.yaml
alloy server list
alloy server status home
alloy server stop home
alloy nodes add .agents/nodes/watch --server home
alloy nodes list --server home
alloy nodes run watch --server home
alloy resources add github deploy-api --server home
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
