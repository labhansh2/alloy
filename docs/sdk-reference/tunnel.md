# Packages `tunnel` and `tunnel/ngrok`

An explicit tunnel publishes authenticated MCP routes, not the whole server. It does not issue credentials, grant access, or enable remote node sessions. See [tunnel usage and exposure](../../tunnel/README.md).

## Opener and session

Import `alloy/tunnel`:

```go
type Opener func(ctx context.Context, target string) (Session, error)
type Session interface {
    URL() string
    Wait() error
    Close() error
}
```

`target` is a server-owned HTTP loopback origin. An opener must honor context during startup/lifetime and leave no running tunnel on failure. A successful session must support concurrent `Wait`/`Close`; `Close` is idempotent, stops/unblocks/joins owned processes, and intentional close/cancellation are normal stops. Unexpected exit should return an error.

`URL` is an HTTPS origin without path, userinfo, query, or fragment. The server starts the opener during `Run` after preflight; configure with `EnableTunnel` and use the [server readiness APIs](server.md#public-mcp-exposure).

## Installed ngrok integration

Import `alloy/tunnel/ngrok`:

```go
func Open(ctx context.Context, target string) (tunnel.Session, error)
type Config struct {
    Executable     string
    StartupTimeout time.Duration
}
func (c Config) Open(ctx context.Context, target string) (tunnel.Session, error)
```

Zero values use `ngrok` from PATH and a 30-second startup deadline. Ngrok installation/account setup is operator-owned; existing configuration or server-side `NGROK_AUTHTOKEN` applies. No implicit installation/login occurs. Alloy does not pass credentials as arguments or print them. External TLS terminates at the tunnel provider, which remains a trusted traffic intermediary.
