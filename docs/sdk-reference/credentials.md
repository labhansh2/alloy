# Package `credentials`

Import `alloy/credentials`. Stores opaque integration records; it defines no OAuth flow, token schema, login policy, client issuance, or grant. See [credential storage](../../credentials/README.md) for implementation details and backend direction.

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

Construction validates without creating files or accessing the keyring. The default store uses hashed paths under `alloy/credentials/v1` in the OS user config directory, encrypted records, and an OS-credential-store key. There is no plaintext fallback. Records are bounded to 1 MiB including encryption overhead. OpenAI preserves its legacy profile layout; these namespaces do not automatically migrate it.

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

`WithRecord` holds a goroutine/process-safe lock for the entire callback, including refresh/save. Do not recursively acquire the same server/integration lock, even for another account. Context bounds lock acquisition; callback network work must use the context itself.

`Load` returns fresh bytes, or `os.ErrNotExist` for a missing record. `Save` encrypts and replaces atomically and takes effect immediately; later callback errors/cancellation do not roll it back. Records are only usable inside callbacks; the default store returns `ErrRecordClosed` afterward.

`Delete` performs local deletion through an optional store capability. Unsupported stores fail without modifying their record. This is not upstream revocation. Google/Anthropic `Managed` helpers accept injected stores, and other integrations can implement their own opaque schemas using the same contract.
