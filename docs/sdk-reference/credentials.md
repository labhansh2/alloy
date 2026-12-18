# Package `credentials`

Import `alloy/credentials`. A store coordinates access to one opaque record. The [authentication driver](authentication.md#trusted-driver-dependency) interprets that record and owns renewal. See the [storage guide](../../credentials/README.md) for an example.

## Use a store with a server

- For default managed storage, supply a stable `server.WithName(name)`.
- For an injected store, use `server.WithCredentialStore(id, store)`. The ID is a named profile or `http/<name>`, `provider/<name>` or `mcp/<name>` for inline auth. Select a distinct record for each independent binding.
- Explicit environment keys read the selected variable and do not use a managed record.

## Namespace and construction

```go
type Namespace struct {
    Server      string
    Integration string
    Account     string
}
func NewStore(namespace Namespace) (Store, error)
```

All labels are required nonsecret metadata: 1–128 ASCII letters/digits/`-`/`_`/`.`, excluding `.` and `..`. They separate records but are not authenticated server identities or a boundary against the host user/trusted code.

Construction validates without creating files or accessing the keyring. The default store uses hashed paths under `alloy/credentials/v1` in the OS user config directory, encrypted records, and an OS-credential-store key. There is no plaintext fallback. Records are bounded to 1 MiB including encryption overhead. Managed records are bound to their configuration. Legacy raw-key and OpenAI records are not automatically imported. See [upgrade guidance](../security.md#vault-and-key-lifecycle).

## Store and record

```go
type Store interface {
    WithRecord(context.Context, func(Record) error) error
}
type Record interface {
    Load() ([]byte, error)
    Save([]byte) error
}
var ErrRecordClosed error
func Delete(ctx context.Context, store Store) error
```

The default implementation of `WithRecord` holds a goroutine/process-safe lock for the entire callback, including refresh/save. Do not recursively acquire the same server/integration lock, even for another account. Context bounds lock acquisition; callback network work must use the context itself.

`Load` returns fresh bytes, or `os.ErrNotExist` for a missing record. `Save` encrypts and replaces atomically and takes effect immediately; later callback errors/cancellation do not roll it back. Records are only usable inside callbacks; the default store returns `ErrRecordClosed` afterward.

### Local deletion

`credentials.Delete(ctx, store)` uses the optional `Delete(context.Context) error` method. Unsupported stores return an error. The default store deletes one local record under lock and keeps the shared encryption key. Use [Server.LogoutAuth](server.md#explicit-authentication) for a registered resource so the driver can preserve required registration metadata. Neither operation revokes upstream access.
