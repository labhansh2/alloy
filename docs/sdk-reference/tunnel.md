# Packages `tunnel` and `tunnel/ngrok`

A tunnel exposes authenticated MCP routes over HTTPS. All other Alloy routes stay local. The tunnel operator terminates TLS and must be trusted. See [tunnel usage and exposure](../../tunnel/README.md).

## Enable a tunnel

1. Register an MCP resource and a scoped client on the Go server. Full same-user access is incompatible with tunneling.
2. Call `srv.EnableTunnel(ngrok.Open)` or pass a custom `Opener` before `Run`.
3. Wait for `srv.TunnelReady()` while monitoring the result of `Run`. Local readiness alone does not establish a public endpoint.
4. Resolve `n.PublicMCP(ctx, name)` under the MCP grant. The returned credential retains the client's existing grants. Protect it when handing settings to a hosted consumer.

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

`URL` is an HTTPS origin without path, userinfo, query, or fragment. The server starts the opener during `Run`; configure with `EnableTunnel` and use the [server readiness APIs](server.md#public-mcp-exposure).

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

Zero values use `ngrok` from PATH and a 30-second startup deadline. Ngrok installation/account setup is operator-owned; existing configuration or server-side `NGROK_AUTHTOKEN` applies. No implicit installation/login occurs. Alloy does not pass credentials as arguments or print them.
