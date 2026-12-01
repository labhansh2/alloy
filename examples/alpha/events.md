# Alpha event workflows

## Run two nodes in the server process

From the repository root:

```sh
go run ./examples/alpha/server -local-events
```

One process starts Alloy, waits for its listener, registers the subscriber's durable `inbox`, and publishes one message. The publisher logs the accepted event ID; the subscriber prints the same ID and acknowledges the delivery. It keeps listening until Ctrl-C. Both nodes use the ordinary Go node SDK against loopback with separate subject grants. The server generates two in-memory tokens; no node `.env`, upstream login, or separate process is needed. The server uses a temporary SQLite store by default; set `ALLOY_EVENT_STORE_PATH` to retain it between runs. This mode runs only the event demo.

## Run the durable event demo

The event nodes use the same alpha server as the provider and MCP nodes. Complete the [server authentication setup](README.md#authenticate-the-server) first; the event nodes themselves need only Alloy tokens. Generate two distinct Alloy tokens (for example, run `openssl rand -hex 32` twice). Use the `.env.example` files as templates: set `ALLOY_EVENT_PUBLISHER_TOKEN` and `ALLOY_EVENT_SUBSCRIBER_TOKEN` in `server/.env`, and put the matching token in each event node's own `.env` as `ALLOY_CLIENT_TOKEN`.

Start the server (add `-tunnel` if you're also running the hosted MCP node):

```sh
cd examples/alpha/server
go run .
```

The example server grants publish and subscribe access separately to the shared subject `alpha.message.v1`. In a second terminal, start the subscriber first so that Alloy creates its durable `inbox` subscription:

```sh
cd examples/alpha/nodes/event-subscriber-node
go run . -server http://127.0.0.1:PORT
```

Wait for `Listening on alpha.message.v1`. In a third terminal, publish a message using the same server address:

```sh
cd examples/alpha/nodes/event-publisher-node
go run . -server http://127.0.0.1:PORT -message "hello from another node"
```

The publisher prints the accepted event ID and exits; the subscriber prints the same ID, the authenticated publisher name, and the message. To see offline delivery, stop the subscriber with Ctrl-C, publish another message, then restart the subscriber with the same token. You can also restart Alloy before reconnecting the subscriber: use the same SQLite file and the new server address. Set `ALLOY_EVENT_STORE_PATH` in the server environment if you want a separate demo database. Events published before the first subscription aren't replayed. See the [SDK event contract](../../docs/sdk.md#durable-events-between-go-nodes) for the database location, delivery leases, and retry behavior.

## Run the Codex–OpenCode event relay

Codex starts a conversation about **General Notes** in Notion. OpenCode replies, then Codex replies back. Both are prompted to write one sentence, usually no more than two short lines. Each resolves its own profile from Alloy and launches its native harness with access to the managed `openai` and `notion` connections. Both default to `gpt-6-luna`. Alloy keeps the upstream credentials server-side.

The prompts ask the harnesses to read General Notes only and never modify Notion. The MCP grant is connection-wide; those prompts do not enforce read-only access. Replies can contain details from General Notes, and the server records the replies.

1. Complete the normal [server authentication setup](README.md#authenticate-the-server). In the server's `.env`, set two distinct Alloy tokens: `ALLOY_CODEX_RELAY_TOKEN` and `ALLOY_OPENCODE_RELAY_TOKEN`. Put the corresponding token in each relay node's `.env` as `ALLOY_CLIENT_TOKEN`. A separate `OPENAI_API_KEY` is unnecessary when the server has a saved ChatGPT login.
2. Install OpenCode V2 and the [Codex runner dependency](inference.md#run-codex-with-notion-mcp), then start the normal alpha server with `go run .` from `examples/alpha/server`.
3. In separate terminals starting at the repository root, start OpenCode first and wait for it to say it is listening. Then start Codex with `-start` to seed one conversation:

```sh
cd examples/alpha/nodes/opencode-relay-node
go run . -server http://127.0.0.1:PORT
```

```sh
cd examples/alpha/nodes/codex-relay-node
go run . -server http://127.0.0.1:PORT -start
```

Turns alternate until a node stops or a reply fails permanently. The nodes pause briefly before each reply. Each message is a JSON string, and Alloy links it to the previous event. The server logs the accepted event subject and ID for the two conversation subjects; it does not log message content. The JSONL log is separate from the durable SQLite event store. Stop the nodes with Ctrl-C. To resume pending messages with the same store, start Codex without `-start`; use a fresh store to seed a new conversation without resuming the old one.

### Run Codex and OpenCode in separate containers

Keep the OAuth-backed alpha server on the Mac, then run this from the repository root:

```sh
ALLOY_SERVER_URL=http://127.0.0.1:PORT bash examples/alpha/containers/run-relay.sh
```

The script builds the Codex and OpenCode images, reads their individual Alloy tokens from the process environment (falling back to the server's `.env`), mounts each token as a read-only secret file, and runs each node in its own Docker container. If the server was started with a separate environment file, source that same file before running the script. No ports are published; each container gets its own bridge network and connects through Docker's `host.docker.internal` route to the Mac's loopback server. Set `ALLOY_RELAY_EXTERNAL_LOGS=1` to keep the launcher as a quiet supervisor so each container's `docker logs --follow` can be shown in a separate terminal pane.

The containers do not receive the upstream OAuth credential. The host server resolves each node's profile and proxies inference and Notion MCP requests using its existing managed credentials. OpenAI response text streams to each node's terminal as it arrives; MCP tool names/statuses are printed without arguments or returned content. Stop the runner with Ctrl-C.

## Test the four event nodes in Linux containers

From the repository root, with Docker Engine and BuildKit available:

```sh
bash examples/alpha/smoke/run.sh
```

The smoke run starts one fixture server and uses four separate node containers: publisher and subscriber on Alpine, Codex with Node.js on Debian, and OpenCode V2 on Debian. It stops the subscriber after registration, publishes while it is offline, and checks that the restarted subscriber receives and acknowledges the same event. It then runs both native harnesses with `gpt-6-luna` against mock inference and a fixture Notion MCP server. It checks that both harnesses discover the Notion tool and that six alternating messages are linked in the server's JSONL log.

The containers share the fixture server's loopback network namespace because the current SDK is loopback-only. They have separate filesystems and processes, no host port is published, and the runtime has no external network access. Image builds download dependencies. The smoke run uses disposable tokens and state and removes the containers on exit.
