# Alpha SDK examples

Small programs using the public Go SDK and the root Go module:

- `server/main.go`: register OpenAI and Notion's hosted MCP, grant a configured client access, and run.
- `node/main.go`: list Notion's native MCP tools through Alloy, then stream one native OpenAI Responses call using `gpt-6-luna`.
- `mcp-call-codex-node/`: Alloy-backed ChatGPT-plan inference, with the Codex SDK handling local Notion MCP calls.
- `mcp-call-api-node/`: API-key inference through Alloy; OpenAI handles hosted MCP calls through Alloy's HTTPS tunnel. Both examples use `gpt-6-luna`.
- `event-publisher-node/`: publish one typed JSON event, print its event ID, and exit.
- `event-subscriber-node/`: listen on a durable subscription and print each received message.

The server supports `-login` and `-tunnel`. Nodes use `-server` to select the local server. Provider, MCP endpoint, prompts, model, and client names are fixed in source. Credentials are not hardcoded. Both MCP-call examples request reads only and may send retrieved content to OpenAI. Their connection-wide grants are not enforced read-only/tool/page restrictions. The minimal node only lists tool names and does not send Notion content to OpenAI.

## Run the durable event demo

The event nodes use the same alpha server as the provider and MCP nodes. Complete the [server authentication setup](#authenticate-the-server) first; the event nodes themselves need only Alloy tokens. Generate two distinct Alloy tokens (for example, run `openssl rand -hex 32` twice). Use the `.env.example` files as templates: set `ALLOY_EVENT_PUBLISHER_TOKEN` and `ALLOY_EVENT_SUBSCRIBER_TOKEN` in `server/.env`, and put the matching token in each event node's own `.env` as `ALLOY_CLIENT_TOKEN`.

Start the server (add `-tunnel` if you're also running the hosted MCP node):

```sh
cd examples/alpha/server
go run .
```

The example server grants publish and subscribe access separately to the shared subject `alpha.message.v1`. In a second terminal, start the subscriber first so that Alloy creates its durable `inbox` subscription:

```sh
cd examples/alpha/event-subscriber-node
go run . -server http://127.0.0.1:PORT
```

Wait for `Listening on alpha.message.v1`. In a third terminal, publish a message using the same server address:

```sh
cd examples/alpha/event-publisher-node
go run . -server http://127.0.0.1:PORT -message "hello from another node"
```

The publisher prints the accepted event ID and exits; the subscriber prints the same ID, the authenticated publisher name, and the message. To see offline delivery, stop the subscriber with Ctrl-C, publish another message, then restart the subscriber with the same token. You can also restart Alloy before reconnecting the subscriber: use the same SQLite file and the new server address. Set `ALLOY_EVENT_STORE_PATH` in the server environment if you want a separate demo database. Events published before the first subscription aren't replayed. See the [SDK event contract](../../docs/sdk.md#durable-events-between-go-nodes) for the database location, delivery leases, and retry behavior.

## Configure the client token

Copy each template to an ignored local environment file:

```sh
cp examples/alpha/server/.env.example examples/alpha/server/.env
cp examples/alpha/node/.env.example examples/alpha/node/.env
```

Generate a random token (for example, `openssl rand -hex 32`) and set the same `ALLOY_CLIENT_TOKEN` in both files. Never commit the real token. This Alloy credential is separate from OpenAI and Notion authentication; the node never needs either upstream credential. The sample client has connection-wide grants for both connections, not a Notion read-only/tool allowlist.

For `mcp-call-codex-node`, generate a **second distinct token** and set it as `ALLOY_MCP_CALL_TOKEN` in `examples/alpha/server/.env` and `ALLOY_CLIENT_TOKEN` in `examples/alpha/mcp-call-codex-node/.env`. The server only registers this client when the optional token is set. That client can use the registered connections; grants are connection-wide. `mcp-call-codex-node` obtains both connections through the node and passes them to the local Codex SDK runner (see below).

For `mcp-call-api-node`, set a **third distinct Alloy token** as `ALLOY_MCP_API_TOKEN` in `server/.env` and `ALLOY_CLIENT_TOKEN` in `mcp-call-api-node/.env`. This client is granted only `openai-api` and `notion`. Keep `OPENAI_API_KEY` only in `server/.env`, never in either node's environment file.

All alpha programs load `.env` from their **working directory**, without overriding exported variables. The commands below run inside each example directory to use its own environment file. You can instead run from the repository root with exported variables or a root-local `.env`.

## Authenticate the server

Set up the registered connections explicitly:

```sh
cd examples/alpha/server
go run . -login
```

`-login` runs Notion setup and OpenAI setup sequentially and exits. Failures are collected so one failed setup does not hide another connection's requirements; cancellation stops the sequence. The fixed method is `browser`. Notion verifies saved OAuth credentials with its token-status endpoint and reuses them if active, otherwise opens its workspace consent flow. Rerunning `-login` can therefore recover a revoked token before its local expiry. OpenAI retains its explicit browser-login behavior for eligible ChatGPT-plan access. Authorization links are also printed if automatic browser opening fails. Use the browser on the server machine: these are local loopback callbacks, not remote-browser pairing.

Both integrations store managed credentials outside the repository. Notion uses the public encrypted credential store with the explicit namespace `alpha / mcp.oauth.notion / default`; tokens, refresh rotation, and client registration stay server-side. If you previously used the Notion-specific implementation, rerun `-login` once; the old record remains untouched in its old namespace. Normal startup never opens a browser: it checks both integrations and reports outstanding requirements. An unavailable OS keyring fails closed, without a plaintext fallback.

### Notion hosted MCP

The endpoint is **`https://mcp.notion.com/mcp`**. Notion hosts it; Alloy does not launch or host a Notion MCP process. Browser OAuth uses PKCE and retains the registration for future refresh/reconnection. Reauthorization reuses its saved loopback callback port; if the port is busy, free it and retry. Notion workspace permissions and administrator policies still apply. The server registers Notion through [generic MCP OAuth](../../mcp/README.md#register-an-oauth-protected-mcp-endpoint), with Notion-specific settings in the example.

As an alternative, eligible Business/Enterprise workspace owners can create a **dedicated Notion MCP token** and set server-only `NOTION_MCP_TOKEN`. This takes precedence over managed OAuth and avoids Notion browser login. `-login` reports that it is configured; only syntax, not remote token validity, is checked at setup. **A normal Notion integration/API token is not a token for the hosted MCP server.** See [Notion's setup and plan requirements](https://developers.notion.com/guides/mcp/get-started-with-mcp).

The node explicitly uses the native MCP SDK with protocol `2026-07-28`, lists the tool catalog (including subsequent pages), and closes its client session. A failed Notion connection stops the example before model inference; it is not silently skipped. No Notion tools are invoked by this example.

### OpenAI

To explicitly save an OpenAI API key instead, change the login call's method to `token`; input is hidden. Configure Notion first or provide its dedicated MCP token, since Notion cannot obtain a workspace credential through OpenAI's key-entry flow.

The server also registers a separate `openai-api` provider whenever `OPENAI_API_KEY` is set. This provider explicitly uses that key, even when a ChatGPT login is saved for `openai`, so the Codex example can retain plan-backed inference while the API example uses separately billed API access. On the existing `openai` provider, saved-login precedence is unchanged and the key remains a fallback only when no managed login exists. Never put an upstream secret in source. See [OpenAI setup](../../docs/server.md#openai-login-and-the-minimal-example) for eligibility, storage, and request constraints.

## Run

From the repository root, start the server without the login flag:

```sh
cd examples/alpha/server
go run .
```

In another terminal starting at the repository root, use its printed URL (or set `ALLOY_SERVER_URL` in the node environment file):

```sh
cd examples/alpha/node
go run . -server http://127.0.0.1:PORT
```

The node calls `listNotionTools(ctx, n)`, then `callModel(ctx, n)`, prints the response, and exits. Neither call needs `n.Run()`. The hardcoded model must be available to the server's account. Edit the code to experiment; these examples intentionally do not expose a configuration interface.

## Publish MCP through ngrok

Install and configure the ngrok CLI separately, or set server-only `NGROK_AUTHTOKEN` in protected environment configuration. Then run:

```sh
cd examples/alpha/server
go run . -tunnel
```

The server prints both its usual local address and a public HTTPS endpoint for each MCP connection. Only MCP routes are published. The provider gateway, event routes, health check, and node handshake stay local. Startup failure or loss of the tunnel stops the server; Ctrl-C stops both listeners and the owned ngrok process. `-login` still performs setup and exits without publishing anything.

The node discovers the published endpoint through `n.PublicMCP(ctx, "notion")`, using its existing Alloy client credential. No public URL or additional MCP token needs to be configured on the node. Grants still cover the whole connection; tool scoping remains outside this slice.

### Run Codex with Notion MCP

The two examples use different MCP execution paths:

```mermaid
flowchart LR
    subgraph local[ChatGPT plan with Codex]
        C[Codex SDK on node] -->|local MCP via Alloy token| G[Alloy MCP gateway]
        C -->|inference via Alloy token| P[Alloy provider gateway]
    end
    G --> N[Notion hosted MCP]
    P --> O[OpenAI ChatGPT-plan inference]

    subgraph hosted[API key with hosted MCP]
        A[OpenAI API on node] -->|hosted MCP over HTTPS + Alloy token| T[Alloy MCP tunnel]
        A -->|inference via Alloy token| Q[Alloy API provider gateway]
    end
    T --> N
    Q --> R[OpenAI API inference]
```

In both paths, Alloy checks the node's existing client token and connection grants, then forwards MCP requests using server-owned Notion credentials. Notion executes the tools; the model/inference provider is separate. Codex manages local MCP discovery and tool execution in the first path. OpenAI's hosted MCP integration consumes the public tunnel in the second path.

The Go node uses `n.Provider(ctx, "openai")` and `n.MCP(ctx, "notion")`, then passes their native URL/token settings to a small JavaScript runner over stdin. The runner uses the official `@openai/codex-sdk`: configure Alloy as its inference provider and Notion as an MCP server, start one thread, and print `result.finalResponse`. **Codex owns MCP discovery and tool execution**; there is no hand-written tool adapter or execution loop.

Install the runner dependency once (Node.js 22+ and pnpm are needed), then run:

```sh
cd examples/alpha/mcp-call-codex-node
pnpm install --frozen-lockfile
go run . -server http://127.0.0.1:PORT
```

Run from this directory so the launcher can find `run.mjs` and the ignored client `.env`. Only the usual `ALLOY_SERVER_URL` and `ALLOY_CLIENT_TOKEN` are needed. No copied OpenAI login, API key, MCP URL, or separate MCP token is required. **A tunnel is unnecessary for this local Codex runner**; use normal server startup or leave an existing tunnel enabled for other consumers.

Inference still goes through Alloy using the server's saved ChatGPT-plan credentials. MCP requests go through Alloy's local gateway using the node's existing Alloy token. The token stays in local runner/CLI processes and is not included in the model prompt. Notion credentials remain server-side.

The runner uses a fresh temporary HOME, CODEX_HOME, and working directory, without ambient Codex auth/config. It disables shell tools and web search, uses a read-only filesystem sandbox, asks only to read General Notes, and removes its temporary session data on exit. This does not enforce read-only Notion access: the Alloy grant remains connection-wide, and Codex can see the registered Notion tools. Inference receives retrieved Notion content. The deadline is five minutes. The runner prints a completed-MCP-call count alongside the final answer.

The earlier direct Responses request with `type: "mcp"` was rejected with HTTP 400, `Unsupported tool type: mcp`. [OpenAI's plan-OAuth limitations](https://developers.openai.com/siwc/token-sharing-open-source/preview-limitations) explicitly exclude hosted MCP/connectors while permitting Codex-managed local MCP tools. The Codex example therefore uses local MCP execution. The separate API-key example below exercises the direct hosted-MCP path instead; neither silently falls back to the other.

### Run OpenAI API with hosted Notion MCP

Set server-only `OPENAI_API_KEY` and the separate Alloy API-node token described above, then start the server with `-tunnel`. In another terminal:

```sh
cd examples/alpha/mcp-call-api-node
go run . -server http://127.0.0.1:PORT
```

This node obtains `n.Provider(ctx, "openai-api")` and `n.PublicMCP(ctx, "notion")`, sends one native OpenAI Responses request containing the discovered HTTPS endpoint and Alloy token, and prints the response and hosted-MCP-call count. There is no Codex process, local MCP client, schema translation, or tool loop. The node needs only its usual Alloy binding; it never reads the OpenAI API key or a manually copied tunnel URL.

The prompt asks to find General Notes and read its metadata without modifying anything. `require_approval: "never"` allows OpenAI to execute tools without an approval round trip; this is not an enforced read-only grant. OpenAI receives the API node's Alloy credential, including its existing grants, and retrieved Notion content. Upstream Notion credentials remain server-side. A missing/unready tunnel fails before inference; a response without hosted MCP calls is not treated as tunnel validation. The request has a one-minute deadline and uses no automatic SDK retries. API usage is billed separately from the ChatGPT plan.

## Other remote or already-running MCP servers

The same `AddMCP(name, mcp.Config{URL, Auth, ...})` registration accepts an existing Streamable HTTP endpoint on Vercel, another HTTPS host, or a server-local loopback HTTP service. Alloy forwards to that endpoint; it does not deploy it or assume ownership of its process. Register it before the login branch if it has an explicit `Login` callback, then add its name to the client's `MCP` grants. Static bearer authentication can use `provider.BearerToken`; public upstreams require an intentional no-op callback. See [remote registration and native client examples](../../mcp/README.md).

This does not add stdio subprocess support or automatically implement every remote service's OAuth flow. Other compatible services can use `mcp.OAuth` with their configuration, or provide `Auth`, `CheckAuth`, and `Login` callbacks for unsupported authentication mechanisms. The Alloy listener itself remains loopback-only even when the upstream is remote.

SDK tests use mock OAuth/MCP servers and cover gateway behavior and Notion authentication; the alpha node test verifies tool discovery without invoking a tool.

### Live validation: 2026-11-29

Before the generic OAuth refactor, a manual side-by-side Rex run completed Notion browser authorization, saved its managed credentials, completed ChatGPT browser authorization, and started the Alloy server. The separately launched node listed the live Notion tool catalog through Alloy, completed its native OpenAI streaming call, and exited successfully. No Notion tool was invoked and no workspace content was sent to OpenAI.

The user also saw an “Invalid MCP state” browser page, but the server received a successful Notion authorization, completed token exchange/storage, and authenticated native tool discovery worked. The cause of that browser message was not established; this does not mean every such message can be ignored. Validation covers this local account/workspace run, not all plans, remote Alloy exposure, Windows runtime behavior, or Notion write operations. Local `.env` files and managed credentials are excluded from commits.

The hosted MCP tool names and page-update behavior are described in [Notion's MCP reference](https://developers.notion.com/guides/mcp/tools-pages-reference). The earlier local insertion adapter has been removed; the example now delegates MCP to the local Codex SDK.

### Live validation: 2026-11-30

A side-by-side Rex run completed explicit generic MCP OAuth and ChatGPT login, then exercised the client against the hosted endpoint. The live catalog exposed flat `insert_content` with `content` and `position`, not the stale `insert_content_after` shape. This was validation of the earlier local function-call implementation, which has since been removed. The initial `luna` ID was rejected; `gpt-6-luna` with streaming Responses completed successfully.

The final client response identified **General Notes** as a database, listed a subset of search results, and reported appending the run log. It explicitly could not establish a complete enumeration of database rows. A separate read-only fetch returned database metadata/schema rather than the appended body, so the write was not independently confirmed by that readback. No additional write was issued to repeat validation. Workspace content was supplied to OpenAI during this workflow; none is included in the checked-in fixture or this validation record.

### Codex SDK validation: 2026-11-30

After server login in Rex, the Codex SDK runner completed using Alloy-provided inference and MCP settings, with a fresh temporary Codex home and no copied upstream credentials. A follow-up read-only run recorded **three completed native MCP calls**. No API key or hosted Responses MCP tool was used; Codex managed the local tool loop. The responses identified General Notes as a database; one listed discovered entries and another asked which entry to read, so these runs do not establish a complete enumeration. The prompts requested no changes, and the final responses reported none. No workspace content is included in the checked-in validation notes.

### API-key hosted MCP validation: 2026-11-30

The API-key hosted-MCP example has not been successfully live-verified. Its code path and endpoint discovery are present, but this should not be read as evidence that OpenAI-managed MCP execution through the tunnel is validated. The native MCP-over-ngrok echo test and Codex-local MCP runs are separate successful validations.
