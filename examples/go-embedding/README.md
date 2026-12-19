# A briefing workflow embedded in Go

Run a named Alloy server and ordinary Go clients as separate processes on the same macOS or Linux user account. The example fetches a report through the HTTP gateway, calls a fake OpenAI Responses API using the native SDK, opens a stateful MCP session and calls a tool. It also renders an OpenCode profile and queues a briefing request for an offline worker. The only service outside Alloy is the example's synthetic loopback upstream.

[The host](host.go) opts in with `server.WithName("briefing")` and `server.WithAccess(server.SameUser())`. [The application](main.go) resolves `node.Config{ServerName: "briefing"}` without project enrollment, `server.json`, an Alloy CLI or a manually distributed Alloy token. Same-user discovery grants full resource and event access to programs that can read the private publication. Use [scoped client access](../isolated-client/README.md) for an application that should receive only selected grants.

## Build and start

From the repository root, with Go installed:

```sh
demo=$(mktemp -d)
go build -o "$demo/briefing" ./examples/go-embedding

# Isolate both discovery and the named SQLite database from your usual state.
export HOME="$demo/home"
export XDG_CONFIG_HOME="$HOME/config"
export ALLOY_HOME="$HOME/.alloy"
mkdir -m 700 "$HOME"
app="$demo/briefing"

"$app" upstream 127.0.0.1:8097 &
upstream_pid=$!
upstream=http://127.0.0.1:8097

"$app" status "$upstream" # setup_required
"$app" setup "$upstream"
"$app" status "$upstream" # ready

"$app" serve "$upstream" &
server_pid=$!
```

Use a disposable shell for these exports. Wait for the `ready` line before launching clients. The upstream prints its URL; choose a different loopback port if 8097 is taken.

The host declares one `service.Custom` auth profile shared by the HTTP and provider connections at the same endpoint. `status` inspects local state; `setup` explicitly provisions the fixture key via `LoginAuth`. Both can run with the fake upstream offline. For portability without a platform keyring, this demo driver persists only the synthetic fixture key and approved endpoint in an external demo record. Real upstream credentials belong in the driver's bound `credentials.Store` or an external secret manager. The Alloy discovery credential is separate and refreshed each time `serve` starts.

## Use the native connections

```sh
"$app" check
"$app" profile
```

`check` prints `daily report`, `morning summary` and `meeting at nine` from three gateway exchanges. It uses the native OpenAI adapter, whose HTTP transport sends the Alloy token only to the assigned provider gateway. The caller context and server exchange deadline bound the call. `profile` resolves the same provider and MCP registration plus the harness options, and prints native OpenCode settings that reference `ALLOY_CLIENT_TOKEN`. It neither prints a token nor starts OpenCode.

## Queue work across a restart

```sh
"$app" subscribe
"$app" publish "prepare the morning briefing"
kill -TERM "$server_pid"
wait "$server_pid"
"$app" serve "$upstream" &
server_pid=$!
```

Wait for `ready`, then run `"$app" receive`. The worker prints the queued event's ID, producer and payload. Press Ctrl-C to exit. `subscribe` and `receive` use the same node label and inbox name; the inbox starts retaining new requests as soon as `subscribe` succeeds. `publish` returns the durable event ID even though the worker is offline. Applications performing side effects should deduplicate by event ID because a delivery can run again.

To try crash recovery, repeat the publish and restart with `kill -KILL "$server_pid"`. The replacement process reclaims the stale name and reopens the same database. Keep the same exported directories and upstream URL. Existing nodes must rediscover after a restart; the old token is invalid. If a second `serve` reports a reserved name, stop the active process instead of removing state files.

Stop the last host and upstream with `kill -TERM "$server_pid" "$upstream_pid"`, then `wait`. The disposable `$demo` directory can be removed after both exit.

## Regression tests

```sh
go test -race -count=1 -v ./examples/go-embedding
```

The test builds the example binary, launches separate host and client processes with an empty `PATH` and a temporary home, and backs them with a synthetic HTTP/MCP upstream. It checks inspection and setup without upstream calls, an unconfigured gateway, profile output, overlapping publishers, native calls after restart and persistent delivery after both graceful shutdown and `SIGKILL`. It also checks that old runtime tokens are rejected after rediscovery. Windows skips the process suite; it depends on Unix signals and discovery-file protections. The opt-in [Docker fixture](../isolated-client/README.md) separately tests broad and scoped clients on the same server.
