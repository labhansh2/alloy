# Configuration and integrations

**Proposal.** The [CLI](../../cmd/alloy/README.md) manages local definitions and explicit setup. Go applications can inject [drivers](../sdk-reference/authentication.md#trusted-driver-dependency) and [stores](../sdk-reference/credentials.md). The following workflows would extend those capabilities.

## Skills and existing configuration

Skills remain proposed named, versioned instruction/artifact resources that profiles can reference. Support both Alloy-managed copies and explicit local file/directory references. Local references remain host-local, not automatically available to a remote harness; storage layout, update/version semantics, and delivery remain open. Loading a skill must never run its scripts or grant permission.

## Future composition and import

During install/setup, offer to discover skills and relevant nonsecret configuration from agents already installed on the device and import the user's approved selection into Alloy. Preview the source, selected items, and conflicts before changing anything; allow skipping import, and never silently copy credentials or overwrite existing setup. Detection, supported formats, storage, and translation between harnesses remain future design work.

Apply progressive disclosure to authoring as well as inspection: start a profile or agent-call node with a small set of choices and useful defaults, then expose model overrides, skill references, and advanced harness-specific options as needed. CLI-guided composition and direct YAML/options/config editing should describe the same choices, not competing models. Profiles remain composition today; full per-harness configuration coverage and [YAML agent-call nodes](programs.md#proposed-yaml-agent-call-nodes) are proposals.

The implemented [definition and setup workflows](../../cmd/alloy/README.md#resource-login-status-and-logout) do not include a generic resource-authoring wizard, `--login` aliases, automatic `.env.example` generation, native-format imports/exports, or executable extensions. Future adapters should support reviewed Claude-compatible MCP and Pi provider formats and power internal harness settings through the same translation layer. Runtime dialects are not a universal MCP configuration standard; unsupported transports/options must be reported, not silently dropped. Imports must never execute stdio commands or copy secrets into definitions.

Remote setup remains future work: identify the consuming host/profile, verify administrative permission, and provision authority securely. Remote callback forwarding, secret delivery, distributed hosts, callable agents, skills, gRPC, and server-side CLI access are not delivered by local JSON composition. See [architectural boundaries](../architecture.md#architectural-boundaries) and [agent execution direction](programs.md#callable-agent-execution).

## Executable extensions and later resource kinds

**Optional escape hatch, not implemented infrastructure.** Built-in declarations should cover ordinary headers, sources, setup URLs, and supported OAuth. Custom code is for genuinely unsupported behavior such as a company's token exchange or an organization's secret service. Prefer native MCP for custom tools rather than invent a general plugin framework.

An integration may live beside `server.json`, for example under `extensions/company-auth/`, or be an installed artifact referenced explicitly. This is not an auto-loaded directory convention. Package related behavior together instead of requiring one executable per callback. A future scaffold/small SDK should hide protocol, cancellation, and error plumbing so authors implement integration behavior.

The versioned invocation protocol, supported languages/packaging, process ownership, and scoped secret handoff need concrete integration tests before design is settled. Inspection must not execute code; a reference must not install dependencies or let an extension grant itself access. In Go embedding, the same custom behavior can use ordinary in-process callbacks or an injected credential `Store`, without a subprocess. See [credential backends](#credential-sources-and-backend-extensions).

Later resource kinds such as callable agents, skills, and gRPC services need their own adapters and lifecycle design, not speculative registration APIs here. Connecting an existing local model endpoint is distinct from managing the model process. Placement and provisioning remain [architectural questions](distribution.md#distribution-and-open-decisions).

## Credential sources and backend extensions

The default is encrypted local storage. Keep the [locked record contract](../sdk-reference/credentials.md) as the extension point for Go applications. Wait for a concrete backend to demonstrate a need before designing a registry or a cross-language API. No particular vendor connector is selected.

A future definition might name a backend or a source of short-lived credentials. Keep the driver responsible for acquiring and applying authority, the backend responsible for opaque persistence and one component responsible for renewal. A remote store must coordinate the entire refresh with locking or versioned conditional writes. Specify cancellation, record lifetime, expiry, deletion and partial failures. Provide adapter examples and conformance tests before expanding the contract.

For automation, consider protected file descriptors or deployment secret injection. Generated environment templates should include only variable names, empty placeholders and setup guidance. Never copy values into a portable definition. Pending logins across processes and [remote provisioning](distribution.md#proposed-service-authentication-and-remote-provisioning) still need coordination.

## Proposed scaffolding and discovery

Capability/schema discovery is not implemented. Future authoring can use an [authenticated discovery protocol](distribution.md#proposed-authenticated-discovery) to learn permitted resources/subjects and payload contracts before generating code. Discovery, repository access, grants, installation, and execution remain distinct.

## Proposed editing and deployments

Keep source in user-owned version control. Agents may propose reviewed diffs; seeing a node or its events does not imply permission to read/edit its source or deploy it. See [source and deployment state](../server.md#source-and-deployment-state).

## Proposed server and node workflows

Background node stop/restart, managed environments, persistent external client registries, and live configuration reload remain future slices. Current foreground launches are not a promise of those features. SDK-authored servers remain first-class; running arbitrary server source would require explicit consent. See [node lifecycle ownership](../node.md#lifecycle-and-execution-ownership) and the [implemented daemon lifecycle](../../cmd/alloy/README.md#lifetime-and-deletion).

## Proposed interactive key issuance

Portable credential issuance is not implemented by `AddClient` or local project registration. A future workflow selects configured accounts/capabilities, reviews enforceable grants and lifetime, and deliberately hands a distinct revocable credential off through protected input/output. Provider-wide access must not be advertised as model-, operation-, or budget-limited. See [delegation policy](distribution.md#proposed-interactive-key-issuance-and-delegation).

## Proposed pairing

Pairing is the proposed direction for connecting the system across machines. Its open design questions and security boundaries live in [Architecture](distribution.md#pairing-direction); this CLI has no pairing command.

## Proposed diagnostics and maintenance

The CLI already runs explicit HTTP and provider verification. Richer diagnostics, automated rotation, backup and recovery, and release upgrades remain open. They must preserve [credential lifecycle boundaries](../security.md#vault-and-key-lifecycle) and distinguish configured, observed, authenticated, and usable states. The implemented [per-user startup integration](../../cmd/alloy/README.md#installation-and-startup) is not a release updater or system-wide boot daemon.
