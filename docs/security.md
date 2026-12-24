# Security boundaries

Alloy should make capabilities easy to compose without confusing **connection, access, execution, and delegation**. This document records the essential trust boundaries and known limits, not a complete security audit or a selected remote-enrollment protocol.

Current API contracts live in the [SDK reference](sdk-reference/README.md), with operational behavior in [Servers](server.md), [CLI](../cmd/alloy/README.md), and [Credentials](../credentials/README.md). For future requirements, see [remote provisioning](#proposed-service-authentication-and-remote-provisioning).

## What is trusted

- **The server host and trusted embedded code:** an administrator or attacker controlling the server process can generally use its available credentials and resources. Encryption at rest does not protect an unlocked process from its host. In-process Go code is not an isolated tenant.
- **Node programs and their execution environment:** Alloy checks capability/event access, but does not sandbox arbitrary application code or stop authorized programs from copying data they receive. CLI-launched programs run with the invoking user's privileges and inherited environment; review their code and launch commands.
- **Configured upstreams and authentication adapters:** fixed destinations and server-owned auth prevent caller-directed credential forwarding, but upstream responses can still contain sensitive or malicious content. Tool descriptions, skills, and event payloads are data, not authority to change grants.

Registration and YAML validation read metadata; they are not code approval, dependency installation, or execution. A node name is descriptive metadata, not proof of identity. A network connection or tunnel is not permission.

## Current access modes

### Scoped SDK clients

Go servers can register operator-provisioned Alloy bearer tokens with separate HTTP, provider, MCP, harness-profile, and exact-subject event grants. Tokens are hashed in the in-memory client registry. Reuse across servers is unsafe; keep tokens out of repositories, URLs, shell arguments, and logs. Sharing an upstream auth profile does not share Alloy grants.

Each new authorized request checks its applicable grants, expiry, and revocation. `RevokeClient` blocks subsequent admissions; it signals owned stdio sessions to stop. Other admitted calls and idle handshake sessions can continue. A token without expiry lasts until revocation/process exit. Persistent enrollment and automatic client-credential renewal are not implemented.

### Same-user access

CLI-managed servers and Go servers configured with [`WithAccess(SameUser())`](sdk-reference/server.md#same-user-access) grant **full resource access** through a protected per-start bearer credential. Programs that can read the binding can exercise this authority even if they were also issued a scoped token. Node names distinguish inboxes within the shared local trust domain. Keep the credential private to that user and host. Same-user access requires a loopback listener. Never forward that port externally.

The Go resource server owns publication. Embedded servers have no CLI lifecycle-control listener. CLI-managed daemons use a separate control credential, bound to the same live generation, for lifecycle and management. The resource credential does not authorize control operations.

A publisher holds an exclusive name lock and a separate exclusive lock on the published file itself. The name lock stores a checksum of that generation's record. Readers check both locks with nonblocking shared probes, so concurrent readers cannot impersonate a publisher and acquiring the name after a crash cannot revive the old record. Lookup sends no network traffic. This is a point-in-time check: a previously constructed client can still send its old bearer to a reused port. Discard old nodes and resolved native clients after shutdown.

Use a trusted, stable Alloy home on a local filesystem with advisory locks and atomic rename. Discovery requires private, user-owned directories (`0700`) and private regular single-link files (`0600`). Linux masks POSIX ACL entries through group permissions; macOS builds require cgo to check for extended ACLs, which are rejected. Where these checks are unavailable, including Windows, discovery fails closed. Explicit URL/token clients do not depend on discovery.

Use a separate OS user or an isolated container for workloads that should have only scoped access. Provide the explicit Alloy URL and a dedicated token through protected input. Keep the Alloy home, user config directory, CLI control records and unrelated credentials out of the workload's filesystem and environment. `host.docker.internal` is an explicit local-container exception, not a discovery target; it needs a trusted route to the loopback listener. See the [isolated-client example](../examples/isolated-client/README.md).

### Network and transport

The default server is local and the SDK resource listener has no administrative HTTP endpoints. Anonymous Go sessions are handshake-only; they do not authorize events or capability access. Browser-origin access is rejected. Loopback does not protect against other local processes or same-user credential theft.

The experimental TypeScript client requires a trusted fetch transport. Its endpoint/redirect checks do not disable runtime/global proxies; callers must control routing before supplying real credentials. Explicit token/configuration values remain sensitive even when SDK instance serialization is redacted. See [TypeScript transport requirements](../sdk/typescript/README.md#choose-the-transport-explicitly).

### Remote access

Use [a trusted HTTPS proxy](../server/README.md#remote-access) and dedicated scoped tokens. Anyone who terminates TLS can read requests, results and bearer credentials. Protect the HTTP hop to Alloy and disable request recording. Each credential keeps all of its grants over every route.

Forwarding the port exposes the entire router, including unauthenticated `/health` and anonymous handshake sessions. A proxy can restrict paths and impose connection limits. A hosted MCP client needs only the intended MCP gateway and, for SDK resolution, its access check. Give it a separate token limited to that connection.

`Run` rejects non-loopback listeners with same-user access. Alloy cannot detect an external proxy forwarding a loopback port. Forwarding alone gives no resource grants, but a leaked local binding would then work remotely. Keep same-user servers private.

## Native connection boundaries

Prefer gateway-backed native connection settings over exporting upstream secrets. Upstream credentials and Alloy client credentials are different authorities; resolved connection settings currently retain the client's existing Alloy grants rather than minting narrower per-resource credentials.

- **HTTP and provider grants** independently cover supported HTTP operations beneath a configured upstream base URL. They do not enforce model, operation, spending, or budget limits.
- **MCP grants** cover the whole configured connection, including new upstream tools/features. There is no per-tool filtering. Gateway session IDs are bound to the scoped client or shared local domain. Anyone with the local credential and a local session ID can use or terminate that session even without a node header. A matching label cannot open a scoped session; revocation ends stdio sessions but admitted HTTP upstream streams may finish.
- **Profiles** compose dependencies; resolving one neither grants those dependencies nor executes a harness.
- **Destinations** are operator-approved. Caller URLs, redirects, headers, and targets must not turn the gateway into an arbitrary credential-injecting proxy. Native response bodies are not secret-scrubbed.

**Stdio execution:** Registering a command in Go authorizes execution as the server OS account. A client with the connection grant can trigger it and exercise all its tools. Trust the executable, its dependencies, the working directory and the path used for resolution. Use an isolated account or sandbox for sensitive hosts. A clean environment and separate processes do not isolate files, network access or OS credentials. Bind only necessary variables. Keep secrets out of arguments. Treat tool output as potentially sensitive; a child can disclose its environment through protocol messages.

Narrower controls require real protocol-aware enforcement or a restricted upstream/account, not a read-only prompt or a claim that transparent forwarding is inherently narrow. Exact forwarding and compatibility behavior belongs in the server's [provider](server.md#native-http-gateway-behavior) and [MCP](server.md#native-mcp-connection-gateway) sections.

## Events and stored application data

Event publishing/subscription permissions are separate. In scoped mode, the authenticated client binding supplies producer identity and owns subscriptions/leases; display names and correlation metadata confer no authority. Local labels partition local inboxes only. A local caller cannot take a scoped lease by choosing its name. Reusing a scoped registration name after restart transfers its existing inboxes subject to current grants.

Event payloads and history persist in SQLite, including events with no subscribers, and there is no automatic pruning. Treat that database and its backups as sensitive data. Credential encryption does not encrypt event history, logs, backups, or process memory. Applications remain responsible for payload validation, handling untrusted content, and idempotent side effects under at-least-once delivery. See [delivery contracts](sdk-reference/node.md#durable-events) and [storage](server.md#event-coordination-and-storage).

## Vault and key lifecycle

The server binds each managed record to a declaration and target. Generic OAuth and MCP OAuth coordinate refresh rotation and persistence. A named Go server's stable storage namespace selects its managed records and default event database across restarts. A fresh per-start Alloy bearer does not rotate or remove those credentials. Namespace ownership rejects an incompatible alias or Alloy home; it is not isolation from trusted in-process code or the host user.

### Encrypted records

The default store hashes the server, integration and account labels into filesystem paths. Authenticated encryption binds each record to the entire versioned namespace, so moving ciphertext to another namespace cannot transfer authority.

The backend uses:

- AES-256-GCM with a fresh random 12-byte nonce for each save.
- A random encryption key stored separately in the OS credential store, under service `alloy.credentials` with an identifier derived from the storage directory.
- Private directories and files, bounded reads, private temporary files, atomic rename, and file/directory synchronization.
- A process-local gate plus an OS-backed `credentials.lock` held across the callback.
- No plaintext fallback when the keyring is unavailable. Existing encrypted records prevent silently replacing a missing encryption key; recovery must be explicit.

Credential reads reject symlinks, nonregular files, and permissive modes. Lock files and final credential directories must also be regular/private as appropriate; saves replace the destination atomically without following a destination symlink. This is not a hostile-code sandbox, a remotely accessible vault, or protection against same-user/administrator compromise or filesystem races by such an attacker. Plaintext returned to callers remains their responsibility; secure memory erasure is not promised.

### Upgrades and recovery

Upgrading named Go storage keeps the existing managed credential lookup for an unchanged `WithName` unless you opt into a different namespace. A changed namespace does not import existing credentials. Choose the event path separately, and [attribute old subscriptions explicitly](../server/README.md#recover-an-unversioned-event-store) before reopening a legacy database with inboxes.

Upgrading from a build predating the shared OAuth policy invalidates existing generic HTTP/provider OAuth records even when the declaration is unchanged. For affected CLI profiles, use `alloy <server> logout <resource>` and then log in again. Old OpenAI SIWC records are also incompatible; if logout cannot clear one, use a fresh credential namespace for setup. Local logout does not revoke upstream authority.

Keep real credentials outside definitions, `.env.example`, inspection output, and ordinary logs. Environment references are explicit credential sources, not isolation from the process/user that can read them. A custom secret backend must define renewal ownership, concurrency, and failure behavior, not only storage calls.

Trusted Go applications can supply their own `credentials.Store`. Headless unlock, CLI-selectable backends, backup and namespace migration remain open. No particular KMS, passphrase scheme, or standalone vault service is selected. At-rest encryption cannot recall credentials already delivered to a node or guarantee erasure of all copies. See [credential storage and extensions](../credentials/README.md).

## Setup and credential use

Local JSON composition and Go declarations implement explicit no-auth, startup-before-login, supported renewal, and local nonrenewing inspection. Embedded Go applications may supply [trusted auth drivers](sdk-reference/authentication.md#trusted-driver-dependency) and [explicit setup hooks](sdk-reference/authentication.md#setup-status-and-errors) as application code. Daemon management uses a local credential distinct from the resource-use token; CLI-mediated setup sessions expire and never log consent URLs or secret replies.

- **Portable definitions:** JSON validation and inspection do not execute extensions, install dependencies, log in, refresh secrets, or change grants. Secret values remain outside the portable definition.
- **Missing configured credentials are not anonymous fallback:** a valid server may expose an unavailable capability pending setup; its calls fail closed. Explicit no-auth still requires Alloy-side access checks. MCP-native mode permits only an initial initialize exchange before recording public access or an OAuth setup requirement; OAuth/backend failure never permits anonymous retry. This is protocol negotiation, not a public Alloy endpoint.
- **Setup and renewal have an owner:** CLI prompting is explicit; normal traffic never opens browsers. Managed renewal coordinates rotation, preserves saved authority on transient failures, and reports genuine re-login needs. Sharing profiles must respect account, issuer, audience/resource, scopes, and credential type.

## Proposed service authentication and remote provisioning

[Current setup](server.md#common-service-and-setup-lifecycle) is controlled locally. Extending it to remote hosts requires separate authority to administer a target.

- **Provision the consuming host:** authorized setup may eventually originate on another approved machine, but must verify the target and provisioning authority over protected transport. Keep credentials where needed rather than replicate them everywhere. Remote OAuth callback handling and any end-to-end secret-delivery protocol remain open.
- **Agent invocation is separate from dependencies:** calling a remote agent does not hand the caller its credentials, workspace, or shell authority. Runtime dependencies and execution location remain explicit. Future server/node shell access requires separately approved authority; pairing alone grants none.

See [agent execution](server.md#callable-agent-execution) for the runtime boundary.

### Human-authorized devices and purpose-bound workloads

Future paired participants and one-purpose jobs should use their own approved identities rather than copies of a broad primary-machine credential. A user may approve broad device access without making that device an administrator of every host or server. Workloads should receive only the authority their task needs; workload federation and short-lived credential exchange remain options, not shipped support. Pairing does not require a dedicated helper process.

When native compatibility requires a usable local credential, say so explicitly. Brokering an operation can keep an upstream secret remote; delivering a credential exposes it to the receiving process/user. An integration cannot promise both direct native authentication and zero credential transfer.

### Proposed interactive key issuance and delegation

`AddClient` registers supplied tokens; it does not issue identities. Future [interactive issuance](cli.md#proposed-interactive-key-issuance) should enforce delegation authority, approved scope/lifetime, independent revocation, and protected secret handoff. Permission to use a capability is not permission to grant it to another principal.

Pairing and enrollment mechanisms remain undecided: SSH access or Tailscale-like reachability is not Alloy authorization. Independent servers do not become one administrative boundary by pairing. Certificate/CA choices, credential exchange, renewal, delegated-grant lifecycle, and disconnected-host revocation behavior need design; no immediate revocation or automatic cascading revocation is promised.

### Proposed discovery authorization

[Discovery](architecture.md#proposed-authenticated-discovery) should reveal only the caller's permitted metadata, never credentials or payload history. Permission to publish on a subject should not reveal other subscribers or their backlog. Discovery cannot grant invocation, repository, deployment, or administrative access; actual operations still check their own permissions.

### Credential sources and backend extensions

The default is encrypted local storage. Keep the [locked record contract](sdk-reference/credentials.md) as the extension point for Go applications. Wait for a concrete backend to demonstrate a need before designing a registry or a cross-language API. No particular vendor connector is selected.

A future definition might name a backend or a source of short-lived credentials. Keep the driver responsible for acquiring and applying authority, the backend responsible for opaque persistence and one component responsible for renewal. A remote store must coordinate the entire refresh with locking or versioned conditional writes. Specify cancellation, record lifetime, expiry, deletion and partial failures. Provide adapter examples and conformance tests before expanding the contract.

For automation, consider protected file descriptors or deployment secret injection. Generated environment templates should include only variable names, empty placeholders and setup guidance. Never copy values into a portable definition. Pending logins across processes and [remote provisioning](#proposed-service-authentication-and-remote-provisioning) still need coordination.
