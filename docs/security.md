# Security boundaries

Alloy should make capabilities easy to compose without confusing **connection, access, execution, and delegation**. This document records the essential trust boundaries and known limits, not a complete security audit or a selected remote-enrollment protocol.

Current API contracts live in the [SDK reference](sdk-reference/README.md), with operational behavior in [Servers](server.md), [CLI](cli.md), and [Credentials](../credentials/README.md). Future requirements below do not add guarantees to today's local prototype.

## What is trusted

- **The server host and trusted embedded code:** an administrator or attacker controlling the server process can generally use its available credentials and resources. Encryption at rest does not protect an unlocked process from its host. In-process Go code is not an isolated tenant.
- **Node programs and their execution environment:** Alloy checks capability/event access, but does not sandbox arbitrary application code or stop authorized programs from copying data they receive. CLI-launched programs run with the invoking user's privileges and inherited environment; review their code and launch commands.
- **Configured upstreams and authentication adapters:** fixed destinations and server-owned auth prevent caller-directed credential forwarding, but upstream responses can still contain sensitive or malicious content. Tool descriptions, skills, and event payloads are data, not authority to change grants.

Registration and YAML validation read metadata; they are not code approval, dependency installation, or execution. A node name is descriptive metadata, not proof of identity. A network connection or tunnel is not permission.

## Current access modes

### Scoped SDK clients

SDK-authored servers normally register operator-provisioned Alloy bearer tokens with separate HTTP, provider, MCP, harness-profile, and exact-subject event grants. Tokens are hashed in the in-memory client registry. Reuse across servers is unsafe; keep tokens out of repositories, URLs, shell arguments, and logs. Sharing an upstream auth profile does not share Alloy grants.

Each new authorized request checks its applicable grants, expiry, and revocation. `RevokeClient` blocks subsequent admissions; it does not cancel already admitted calls/streams or terminate an idle handshake session. A token without expiry lasts until revocation/process exit. Persistent enrollment and automatic client-credential renewal are not implemented.

### Same-user CLI servers

CLI-managed servers deliberately enable **full same-OS-user authority** through a protected per-start runtime credential. Same-user processes are trusted administrators, not isolated nodes; node names distinguish inboxes but do not restrict access. Keep this credential private to that user/host, not in containers or remote deployments. Full-access mode cannot be combined with public MCP tunneling.

The CLI lifecycle-control listener is separate from the SDK resource listener. Details of private files and binding lookup belong in [CLI authority](cli.md#same-user-authority-and-local-nodes).

### Network and transport

The default server is local and the SDK resource listener has no administrative HTTP endpoints. Anonymous Go sessions are handshake-only; they do not authorize events or capability access. Browser-origin access is rejected. Loopback does not protect against other local processes or same-user credential theft.

Optional public tunneling exposes only authenticated MCP routes, not HTTP/provider/event routes or node sessions. The tunnel operator is a trusted traffic intermediary; public HTTPS is not end-to-end privacy from that operator. See [tunnel boundaries](../tunnel/README.md).

The experimental TypeScript client requires a trusted fetch transport. Its endpoint/redirect checks do not disable runtime/global proxies; callers must control routing before supplying real credentials. Explicit token/configuration values remain sensitive even when SDK instance serialization is redacted. See [TypeScript transport requirements](../sdk/typescript/README.md#choose-the-transport-explicitly).

## Native connection boundaries

Prefer gateway-backed native connection settings over exporting upstream secrets. Upstream credentials and Alloy client credentials are different authorities; resolved connection settings currently retain the client's existing Alloy grants rather than minting narrower per-resource credentials.

- **HTTP and provider grants** independently cover supported HTTP operations beneath a configured upstream base URL. They do not enforce model, operation, spending, or budget limits.
- **MCP grants** cover the whole configured connection, including new upstream tools/features. There is no per-tool filtering. Gateway session IDs are client-bound; revocation checks on new exchanges do not cancel already admitted streams.
- **Profiles** compose dependencies; resolving one neither grants those dependencies nor executes a harness.
- **Destinations** are operator-approved. Caller URLs, redirects, headers, and targets must not turn the gateway into an arbitrary credential-injecting proxy. Native response bodies are not secret-scrubbed.

Narrower controls require real protocol-aware enforcement or a restricted upstream/account, not a read-only prompt or a claim that transparent forwarding is inherently narrow. Exact forwarding and compatibility behavior belongs in the server's [provider](server.md#native-http-gateway-behavior) and [MCP](server.md#native-mcp-connection-gateway) sections.

## Events and stored application data

Event publishing/subscription permissions are separate. In scoped mode, the authenticated client binding supplies producer identity and owns subscriptions/leases; display names and correlation metadata confer no authority. Same-user CLI mode intentionally uses the broader local trust boundary described above.

Event payloads and history persist in SQLite, including events with no subscribers, and there is no automatic pruning. Treat that database and its backups as sensitive data. Credential encryption does not encrypt event history, logs, backups, or process memory. Applications remain responsible for payload validation, handling untrusted content, and idempotent side effects under at-least-once delivery. See [delivery contracts](sdk-reference/node.md#durable-events) and [storage](server.md#event-coordination-and-storage).

## Vault and key lifecycle

Managed credential storage uses encrypted records with keys protected by the OS credential store; affected integrations fail rather than fall back to plaintext. Generic OAuth and MCP OAuth coordinate refresh rotation and persistence. Declarative records bind authority to profile/configuration and use explicit server namespaces or injected stores.

Upgrading from before the shared OAuth policy change invalidates existing generic HTTP/provider OAuth records even when the declaration is unchanged. For affected CLI profiles, use `alloy <server> logout <resource>` and then log in again. Old OpenAI SIWC records are also incompatible; if logout cannot clear one, use a fresh credential namespace for setup. Local logout does not revoke upstream authority.

Keep real credentials outside definitions, `.env.example`, inspection output, and ordinary logs. Environment references are explicit credential sources, not isolation from the process/user that can read them. A custom secret backend must define renewal ownership, concurrency, and failure behavior, not only storage calls.

Headless unlock, external backends, backup/recovery, and credential namespace migration still need design. No particular KMS, passphrase scheme, or standalone vault service is selected. At-rest encryption cannot recall credentials already delivered to a node or guarantee erasure of all copies. See [credential storage and extensions](../credentials/README.md).

## Proposed service authentication and remote provisioning

Local JSON composition and Go declarations implement explicit no-auth, startup-before-login, supported renewal, and local nonrenewing inspection. Embedded Go applications may supply [trusted auth drivers](sdk-reference/service.md#trusted-driver-dependency) and [explicit setup hooks](sdk-reference/service.md#setup-status-and-errors) as application code. Daemon management uses a local credential distinct from the resource-use token; CLI-mediated setup sessions expire and never log consent URLs or secret replies. Remote administration remains future work. The requirements for extending this model are:

- **Definitions are not executable authority:** JSON validation/inspection must not execute extensions, install dependencies, log in, refresh secrets, or change grants. Secret values remain outside the portable definition.
- **Missing configured credentials are not anonymous fallback:** a valid server may expose an unavailable capability pending setup; its calls fail closed. Explicit no-auth still requires Alloy-side access checks. MCP-native mode permits only an initial initialize exchange before recording public access or an OAuth setup requirement; OAuth/backend failure never permits anonymous retry. This is protocol negotiation, not a public Alloy endpoint.
- **Setup and renewal have an owner:** CLI prompting is explicit; normal traffic never opens browsers. Managed renewal coordinates rotation, preserves saved authority on transient failures, and reports genuine re-login needs. Sharing profiles must respect account, issuer, audience/resource, scopes, and credential type.
- **Provision the consuming host:** authorized setup may eventually originate on another approved machine, but must verify the target and provisioning authority over protected transport. Keep credentials where needed rather than replicate them everywhere. Remote OAuth callback handling and any end-to-end secret-delivery protocol remain open.
- **Agent invocation is separate from dependencies:** calling a remote agent does not hand the caller its credentials, workspace, or shell authority. Runtime dependencies and execution location remain explicit. Future server/node shell access requires separately approved authority; pairing alone grants none.

The detailed service model and [agent execution](server.md#callable-agent-execution) belong in Servers; pairing and host distribution remain [architectural questions](architecture.md#distribution-and-open-decisions).

### Human-authorized devices and purpose-bound workloads

Future paired participants and one-purpose jobs should use their own approved identities rather than copies of a broad primary-machine credential. A user may approve broad device access without making that device an administrator of every host or server. Workloads should receive only the authority their task needs; workload federation and short-lived credential exchange remain options, not shipped support. Pairing does not require a dedicated helper process.

When native compatibility requires a usable local credential, say so explicitly. Brokering an operation can keep an upstream secret remote; delivering a credential exposes it to the receiving process/user. An integration cannot promise both direct native authentication and zero credential transfer.

### Proposed interactive key issuance and delegation

`AddClient` registers supplied tokens; it does not issue identities. Future [interactive issuance](cli.md#proposed-interactive-key-issuance) should enforce delegation authority, approved scope/lifetime, independent revocation, and protected secret handoff. Permission to use a capability is not permission to grant it to another principal.

Pairing and enrollment mechanisms remain undecided: SSH access or Tailscale-like reachability is not Alloy authorization. Independent servers do not become one administrative boundary by pairing. Certificate/CA choices, credential exchange, renewal, delegated-grant lifecycle, and disconnected-host revocation behavior need design; no immediate revocation or automatic cascading revocation is promised.

### Proposed discovery authorization

[Discovery](architecture.md#proposed-authenticated-discovery) should reveal only the caller's permitted metadata, never credentials or payload history. Permission to publish on a subject should not reveal other subscribers or their backlog. Discovery cannot grant invocation, repository, deployment, or administrative access; actual operations still check their own permissions.
