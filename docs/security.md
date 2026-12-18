# Security boundaries

Alloy should make capabilities easy to compose without confusing **connection, access, execution, and delegation**. This document records the essential trust boundaries and known limits, not a complete security audit or a selected remote-enrollment protocol.

Current API contracts live in the [SDK reference](sdk-reference/README.md), with operational behavior in [Servers](server.md), [CLI](../cmd/alloy/README.md), and [Credentials](../credentials/README.md). For future requirements, see [distribution and access](plans/distribution.md).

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

The CLI lifecycle-control listener is separate from the SDK resource listener. Details of private files and binding lookup belong in [CLI authority](../cmd/alloy/README.md#same-user-authority-and-local-nodes).

### Network and transport

The default server is local and the SDK resource listener has no administrative HTTP endpoints. Anonymous Go sessions are handshake-only; they do not authorize events or capability access. Browser-origin access is rejected. Loopback does not protect against other local processes or same-user credential theft.

The experimental TypeScript client requires a trusted fetch transport. Its endpoint/redirect checks do not disable runtime/global proxies; callers must control routing before supplying real credentials. Explicit token/configuration values remain sensitive even when SDK instance serialization is redacted. See [TypeScript transport requirements](../sdk/typescript/README.md#choose-the-transport-explicitly).

### Public MCP ingress

The tunnel forwards to a separate loopback listener containing only MCP access checks and MCP HTTP routes. Health, provider, event, and node handshake routes are not mounted there. All MCP exchanges retain existing token, grant, revocation, session-isolation, and transport-limit checks. Browser-origin requests remain unsupported.

TLS terminates at the tunnel provider, which is part of the trust boundary and can observe traffic and Alloy bearer credentials. The final hop from the local agent to Alloy is loopback HTTP. Alloy launches ngrok with request inspection disabled and suppresses raw process diagnostics, but does not claim to disable provider-side logging or override all existing agent policies. Upstream MCP bodies/results are not scrubbed. Treat public URLs as discoverable; the URL itself is not authorization.

The same client grants apply on both listeners. See [publishing an endpoint](../tunnel/README.md).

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

The server binds each managed record to a declaration and target. Generic OAuth and MCP OAuth coordinate refresh rotation and persistence. A local namespace separates records; it does not protect them from trusted in-process code or the host user.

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

Upgrading from a build predating the shared OAuth policy invalidates existing generic HTTP/provider OAuth records even when the declaration is unchanged. For affected CLI profiles, use `alloy <server> logout <resource>` and then log in again. Old OpenAI SIWC records are also incompatible; if logout cannot clear one, use a fresh credential namespace for setup. Local logout does not revoke upstream authority.

Keep real credentials outside definitions, `.env.example`, inspection output, and ordinary logs. Environment references are explicit credential sources, not isolation from the process/user that can read them. A custom secret backend must define renewal ownership, concurrency, and failure behavior, not only storage calls.

Trusted Go applications can supply their own `credentials.Store`. Headless unlock, CLI-selectable backends, backup and namespace migration remain open. No particular KMS, passphrase scheme, or standalone vault service is selected. At-rest encryption cannot recall credentials already delivered to a node or guarantee erasure of all copies. See [credential storage and extensions](../credentials/README.md).

## Setup and credential use

Local JSON composition and Go declarations implement explicit no-auth, startup-before-login, supported renewal, and local nonrenewing inspection. Embedded Go applications may supply [trusted auth drivers](sdk-reference/authentication.md#trusted-driver-dependency) and [explicit setup hooks](sdk-reference/authentication.md#setup-status-and-errors) as application code. Daemon management uses a local credential distinct from the resource-use token; CLI-mediated setup sessions expire and never log consent URLs or secret replies.

- **Portable definitions:** JSON validation and inspection do not execute extensions, install dependencies, log in, refresh secrets, or change grants. Secret values remain outside the portable definition.
- **Missing configured credentials are not anonymous fallback:** a valid server may expose an unavailable capability pending setup; its calls fail closed. Explicit no-auth still requires Alloy-side access checks. MCP-native mode permits only an initial initialize exchange before recording public access or an OAuth setup requirement; OAuth/backend failure never permits anonymous retry. This is protocol negotiation, not a public Alloy endpoint.
- **Setup and renewal have an owner:** CLI prompting is explicit; normal traffic never opens browsers. Managed renewal coordinates rotation, preserves saved authority on transient failures, and reports genuine re-login needs. Sharing profiles must respect account, issuer, audience/resource, scopes, and credential type.

See [distribution and access proposals](plans/distribution.md) for open questions about remote setup, delegation and discovery.
