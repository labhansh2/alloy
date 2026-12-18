# Credential storage

A store coordinates access to one opaque record. The authentication driver interprets its contents and decides when to renew credentials. The default backend encrypts records on disk and keeps the encryption key in the OS credential store.

## Store selection and renewal

- **Managed credentials:** pass a stable `server.WithName(name)` when creating the server. Provider presets default to managed keys. Use [explicit setup](../docs/sdk-reference/server.md#explicit-authentication) to provision credentials.
- **Injected store:** use `server.WithCredentialStore(id, store)` for a [named profile or inline binding](../docs/sdk-reference/credentials.md#use-a-store-with-a-server). The same mechanism works across HTTP, provider and MCP registrations.
- **Environment key:** select `service.Environment(name)` explicitly. The server reads that variable without creating a managed key record.

Records are bound to the declaration and target. Alloy leaves legacy raw keys and OpenAI account files untouched. Run explicit setup for a new managed key. For existing OAuth records, see the [upgrade guidance](../docs/security.md#vault-and-key-lifecycle).

A managed OAuth driver loads, validates, renews and saves under the record lock. Transient failures preserve the saved record. Withdrawn consent or expired refresh authority can require explicit login. See [login and renewal](../docs/server.md#alloy-owned-renewal-and-availability) for browser consent and locking.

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

## Logout and deletion

Use `srv.LogoutAuth` for registered resources. It reports affected consumers of a shared profile and lets the driver retain required registration metadata. Local logout cannot revoke upstream authority or recall credentials already used in flight.

`credentials.Delete(ctx, store)` removes an account record from the default encrypted store under its cross-process lock; custom stores may implement `Delete(context.Context) error` or fail as unsupported. It preserves other records and the shared encryption key.

The default store has no encryption-key rotation, backup/import tooling or alternate headless unlock source. See [backend proposals](../docs/plans/integrations.md#credential-sources-and-backend-extensions) for possible extensions.
