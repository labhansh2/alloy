# Credential storage

`credentials.Delete(ctx, store)` removes an account record from the default encrypted store under its cross-process lock; custom stores may implement `Delete(context.Context) error` or fail as unsupported. It preserves other records and the shared encryption key. This is local logout, not upstream revocation.

`alloy/credentials` is a small public contract for **Alloy-owned** credentials. It stores opaque bytes; it does not know whether a record holds an API key, OAuth tokens, or another integration's credential schema.

`internal/credentialstore` implements the default encrypted file/keyring backend. Integration-specific login, refresh, entitlement checks, and account identity rules stay with the integration.

## Use from a custom integration

```go
store, err := credentials.NewStore(credentials.Namespace{
    Server: "home",
    Integration: "provider.custom",
    Account: "work",
})
if err != nil {
    return err
}

return store.WithRecord(ctx, func(record credentials.Record) error {
    saved, err := record.Load()
    if err != nil && !errors.Is(err, os.ErrNotExist) {
        return err
    }

    // Your integration decodes saved, obtains or refreshes credentials using
    // ctx, and serializes the complete replacement record.
    next, err := refreshOrAcquire(ctx, saved)
    if err != nil {
        return err
    }

    return record.Save(next)
})
```

Imports are `alloy/credentials`, `errors`, and `os`. The illustrative `refreshOrAcquire` function belongs to the integration; no common token format is imposed. Custom implementations can satisfy the `Store` and `Record` interfaces without importing Alloy internals. Inject stores through `server.WithCredentialStore` for any supported declaration.

### Lock and record semantics

- `NewStore` validates explicit namespace labels without creating directories or accessing the OS keyring.
- `WithRecord` serializes the callback across goroutines and processes. Accounts within a server/integration share a directory lock and encryption key.
- Keep load, refresh, and save in **one callback**. Separate load/save callbacks allow concurrent refresh races.
- A record is only usable during its callback. Afterwards, the default backend returns `ErrRecordClosed` from its `Load` and `Save` methods.
- `Load` returns a fresh buffer; an absent record matches `os.ErrNotExist`. An absent record does not initialize an encryption key.
- Each `Save` immediately encrypts and atomically replaces the record. A later callback error does not roll it back; this is a locked operation, not a database transaction.
- Context cancellation bounds lock acquisition. Callback code must use the context for its own network requests and cancellation. A completed save is not undone by cancellation.
- Do not recursively acquire the same server/integration lock. Payloads including encryption overhead are limited to one MiB.

## Namespaces and protection

The default location is the OS user configuration directory beneath `alloy/credentials/v1/`. Server, integration, and account labels are hashed into path components to avoid case-insensitive or reserved-filename collisions. Authenticated encryption also binds the complete versioned namespace tuple. Labels are nonsecret metadata, limited to 1–128 ASCII letters, digits, `-`, `_`, and `.`, excluding `.` and `..`.

Server labels are explicitly supplied by trusted application code, not automatically generated identities or authorization grants. This namespace separation does not stop trusted in-process code or the host user from opening another namespace.

The backend uses:

- AES-256-GCM with a fresh random 12-byte nonce for each save.
- A random encryption key stored separately in the OS credential store, under service `alloy.credentials` with an identifier derived from the storage directory.
- Private directories and files, bounded reads, private temporary files, atomic rename, and file/directory synchronization.
- A process-local gate plus an OS-backed `credentials.lock` held across the callback.
- No plaintext fallback when the keyring is unavailable. Existing encrypted records prevent silently replacing a missing encryption key; recovery must be explicit.

Credential reads reject symlinks, nonregular files, and permissive modes. Lock files and final credential directories must also be regular/private as appropriate; saves replace the destination atomically without following a destination symlink. This is not a hostile-code sandbox, a remotely accessible vault, or protection against same-user/administrator compromise or filesystem races by such an attacker. Plaintext returned to callers remains their responsibility; secure memory erasure is not promised.

## Provider credentials

All built-in provider presets use the server's shared managed API-key lifecycle and namespace by default. Explicit environment sources are also supported. OpenAI's old account and browser-login implementation has been removed. Its existing encrypted account files and keyring entries are left untouched, but are not read, migrated, or imported. Set up an API key through the server login flow.

Google and Anthropic also retain helpers for explicitly injected managed stores. CLI-managed keys retain their raw-key records and existing namespaces. Shared HTTP authentication mechanics live in `internal/http` and do not change encrypted storage formats. Future node CLI utility authentication and credential handoff remain separate design work.

Encryption-key rotation, backup/import tooling, and alternate headless unlock sources are not implemented by this store. Local deletion/logout is supported as described above; remote revocation remains integration-specific.

## Proposed sources and backend extensions

Go [service declarations](../docs/sdk-reference/service.md) and CLI JSON definitions support managed records and explicit environment references, inline or through optional named profiles. `server.WithName` supplies a stable namespace; injected stores remain separate runtime dependencies. New records bind authority to configuration and do not reinterpret legacy raw-key/OpenAI records. Generic OAuth uses the same locked store contract for renewal. The proposals below concern executable extensions and broader backend/provisioning support.

**Proposal: keep the current default and defer a broader store extension system.** The current split is a sound starting point: Alloy provides one default encrypted file store with its key protected by the OS credential store, while the small `credentials.Store`/`Record` contract allows trusted Go embedding applications to supply another backend with `server.WithCredentialStore`. Do not add a connector registry, plugin protocol, or extra abstraction until a concrete backend demonstrates a need. If external stores become a recurring use case, improve the extension experience around this contract—document its concurrency, record-lifetime, deletion, and failure semantics; provide adapter examples and conformance tests; and make any necessary coordination requirements explicit. Revisit the contract itself only against real backend requirements, especially the requirement to hold a lock across the full callback for safe OAuth refresh rotation. This proposal does not commit to a Vault or other vendor-specific connector.

**Design direction, not a new vault or extension API.** JSON-first service profiles should select an explicit credential source, with encrypted Alloy-managed records as the interactive default. Environment variables are references, not another persisted login; no silent fallback to a host user's unrelated account. Optional `.env.example` generation should include only declared variable names, empty placeholders, and acquisition guidance. Automation may use protected files/FDs or deployment secret injection. Never write actual secrets to the declaration or generated example file.

Keep three responsibilities separate: an authentication driver obtains/validates/renews/applies credentials; a backend stores opaque records; an external source may supply short-lived authority without Alloy owning its persistence. The existing Go `Store`/`Record` injection boundary remains useful. A future JSON definition could refer to a registered backend/source by name; exact configuration and a language-neutral extension protocol are deferred until concrete implementations validate the design. A generic `Get`/`Set` backend is not automatically safe for rotating refresh tokens: require coordinated locking or generation/compare-and-swap with defined cancellation, expiry, deletion, and failure semantics.

An organization's secret service is a concrete intended use for custom integration code. For CLI-managed servers, a future optional integration scaffold/SDK should hide protocol, cancellation, and error plumbing while the author implements backend behavior. Existing Go embedding can inject a `Store` directly, without launching another executable. Neither path should require custom code for the built-in encrypted store or ordinary environment references; see [extension ownership and ergonomics](../docs/server.md#executable-extensions-and-later-resource-kinds).

Profile reuse is explicit and must verify account, issuer, audience/resource, scopes, and accepted credential type. One logical account may need separate REST/MCP/CLI token records. One owner coordinates refresh rotation; the CLI and an external helper must not independently rotate the same token. Shared-profile logout must identify affected consumers, block new acquisitions as appropriate, and distinguish local removal from upstream revocation; already materialized credentials or in-flight calls cannot be recalled magically.

For managed profiles, Alloy—not the user—should perform supported renewal/reacquisition, coordinate concurrent consumers, validate replacement credentials, and save rotating token sets before releasing the renewal lock. Authorization should usually be a one-time setup rather than periodic manual token copying. The upstream controls whether renewal is possible; expired/revoked refresh credentials, withdrawn consent, or changed permissions can still require explicit re-login. Treat transient transport/service failures separately, preserve existing valid records, and never fall back silently to another account or launch interactive setup during requests. Generic standard OAuth profiles should use the same lifecycle as known-service presets without custom code; external sources/backends must declare which component owns renewal.

See [server renewal and availability](../docs/server.md#alloy-owned-renewal-and-availability) for how OAuth login and renewal use the record lock. Broader cross-process coordination of pending logins remains future work.

For distributed capability hosts, credentials generally remain where consumed. An authorized user should eventually provision a selected host/profile from any approved machine without replicating secrets to every host. Verify destination identity and provisioning authority, protect secret transport, and report failures without plaintext fallback. Prefer a direct protected delivery path if the coordinator must not see plaintext; the transport/encryption/callback protocol is not selected yet. See [remote-provisioning requirements](../docs/security.md#proposed-service-authentication-and-remote-provisioning).
