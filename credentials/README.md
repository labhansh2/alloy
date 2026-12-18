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

## Store selection and renewal

Use [service declarations](../docs/sdk-reference/service.md) for managed records or explicitly selected environment variables. `server.WithName` supplies the managed namespace. `server.WithCredentialStore` injects a Go store for a specific binding. Record compatibility depends on the declaration and target. Alloy does not silently import legacy raw keys or OpenAI records.

One owner must coordinate refresh rotation. A managed OAuth driver loads, validates, renews and saves under the record lock. A transient failure preserves the saved record; withdrawn consent or expired refresh authority can require explicit login. Shared-profile logout reports affected consumers and cannot recall credentials already used in flight.

See [login and renewal](../docs/server.md#alloy-owned-renewal-and-availability) for browser consent and locking, and [backend proposals](../docs/plans/integrations.md#credential-sources-and-backend-extensions) for possible extensions.
