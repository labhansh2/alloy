# Credential storage

A store coordinates access to one opaque record. The authentication driver interprets its contents and decides when to renew credentials. The default backend encrypts records on disk and keeps the encryption key in the OS credential store.

## Store selection and renewal

- **Managed credentials:** pass a stable `server.WithName(name)` when creating the server. It defaults the storage namespace; use `server.WithStorageNamespace(namespace)` when another project shares the alias but needs independent credentials and default events. Reuse the alias, namespace, OS user config directory and Alloy home to reopen records. Provider presets default to managed keys. Use [explicit setup](../docs/sdk-reference/server.md#explicit-authentication) to provision credentials.
- **Injected store:** use `server.WithCredentialStore(id, store)` for a [named profile or inline binding](../docs/sdk-reference/credentials.md). The same mechanism works across HTTP, provider and MCP registrations.
- **Environment key:** select `service.Environment(name)` explicitly. The server reads that variable without creating a managed key record.

Records are bound to the declaration and target. Same-user discovery credentials rotate every start independently of these upstream records. Selecting a new namespace does not copy credentials; provision them explicitly. Alloy leaves legacy raw keys and OpenAI account files untouched. Run explicit setup for a new managed key. For existing OAuth records, see the [upgrade guidance](../docs/security.md#vault-and-key-lifecycle).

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

### Avoid refresh races

Keep load, refresh and save inside one `WithRecord` callback. A second callback may see a different record. Use the caller's context for network requests and never retain the record after the callback returns. A completed save survives a later error.

Accounts in the default store share a lock within a server and integration. Re-entering that lock can deadlock. See [record lifetime, limits and errors](../docs/sdk-reference/credentials.md#store-and-record).

## Choose a namespace

Use stable, nonsecret server, integration and account labels. Assign independent credentials different records. If the keyring is unavailable, restore access before retrying. Keep the existing encrypted files: a new key cannot decrypt them. See [namespace rules](../docs/sdk-reference/credentials.md#namespace-and-construction) and [storage protections](../docs/security.md#encrypted-records).

## Logout and deletion

Use `srv.LogoutAuth` for registered resources. It reports affected consumers of a shared profile and lets the driver retain required registration metadata. Local logout cannot revoke upstream authority or recall credentials already used in flight.

`credentials.Delete(ctx, store)` removes an account record from the default encrypted store under its cross-process lock; custom stores may implement `Delete(context.Context) error` or fail as unsupported. It preserves other records and the shared encryption key.

The default store has no encryption-key rotation, backup/import tooling or alternate headless unlock source. See [backend proposals](../docs/security.md#credential-sources-and-backend-extensions) for possible extensions.
