# Alpha SDK examples

Small programs using the public Go SDK and the root Go module:

- `server/main.go`: register OpenAI and Notion's hosted MCP, grant a configured client access, and run.
- `node/main.go`: list Notion's native MCP tools through Alloy, then stream one native OpenAI Responses call using `gpt-6-luna`.
- `mcp-call/main.go`: a separate node that calls OpenAI's Responses API and Notion MCP through the alpha server. It searches for **General Notes**, reads the page, lists its nodes, then asks Notion MCP to append a concise run log to that same page. Its model ID is hardcoded as `gpt-6-luna`.

The server exposes only `-login`; the nodes expose only `-server`. Provider, MCP endpoint, prompts, model, and client names are fixed in source. Credentials are not hardcoded. The chatbot may send page content to OpenAI and modifies Notion by appending a log entry; the minimal node only lists tool names and does not send Notion content to OpenAI.

## Configure the client token

Copy each template to an ignored local environment file:

```sh
cp examples/alpha/server/.env.example examples/alpha/server/.env
cp examples/alpha/node/.env.example examples/alpha/node/.env
```

Generate a random token (for example, `openssl rand -hex 32`) and set the same `ALLOY_CLIENT_TOKEN` in both files. Never commit the real token. This Alloy credential is separate from OpenAI and Notion authentication; the node never needs either upstream credential. The sample client has connection-wide grants for both connections, not a Notion read-only/tool allowlist.

For `mcp-call`, generate a **second distinct token** and set it as `ALLOY_MCP_CALL_TOKEN` in `examples/alpha/server/.env` and `ALLOY_CLIENT_TOKEN` in `examples/alpha/mcp-call/.env`. The server only registers this client when the optional token is set. That client can use the whole registered Notion MCP connection and OpenAI provider gateway; the node narrows which Notion tools it exposes to the model, but the server grant itself is connection-wide.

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

Alternatively, export `OPENAI_API_KEY` in the server's environment when no managed login is saved. Never put an upstream secret in source. See [OpenAI setup](../../docs/server.md#openai-login-and-the-minimal-example) for eligibility, storage, and request constraints.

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

Run `mcp-call` as an additional node (with its separate token configured):

```sh
cd examples/alpha/mcp-call
go run . -server http://127.0.0.1:PORT
```

It connects to both `n.Provider(ctx, "openai")` and `n.MCP(ctx, "notion")`; both gateways are served by the same alpha server. OpenAI's Responses API can call MCP directly when it can reach a public/remote MCP server, as in the TypeScript example you shared. **It cannot reach this alpha server's loopback-only gateway**, and Notion's upstream OAuth credential must remain server-side. So this node lists Notion tools, exposes `notion-search` and `notion-fetch` using their discovered schemas, plus a restricted `notion_append_log` function backed by `notion-update-page`, to OpenAI, then executes requested tools locally through its authenticated Alloy MCP session. This preserves the server credential boundary but requires a local tool-call loop. The model is `gpt-6-luna` in source. The request loop is bounded and has a five-minute deadline. Responses use native streaming and wait for `response.completed` before acting on function calls; failed, incomplete, or truncated streams stop the workflow.

The bot can read Notion page content and send it to OpenAI, and can append content to the selected page. Review the prompt and workspace permissions before running. It is a one-shot prototype, not a persistent interactive chat history; the log is an appended Notion entry. The example requires the hosted tool names and an advertised flat `notion-update-page` schema supporting `insert_content`, `page_id`, and `content`. It exits before inference if that schema is unavailable rather than guessing the REST Markdown API shape. The model supplies only the page ID and new log content. Code fixes the command to `insert_content`, the position to `{"type":"end"}`, and `allow_async` to false; it rejects extra fields, replacement commands, alternate positions, and property edits. Choosing the intended page still depends on the workflow; this is not server-side page authorization. Mock tests cover paginated discovery, native reasoning/history, the eight-call limit, final completion after call eight, native insertion payloads, and rejection of overwrite attempts before upstream access. A live catalog inspection on 2026-11-30 confirmed this flat MCP payload; the captured tool definition is retained in `mcp-call/testdata/notion-update-page.json` for regression tests.

## Other remote or already-running MCP servers

The same `AddMCP(name, mcp.Config{URL, Auth, ...})` registration accepts an existing Streamable HTTP endpoint on Vercel, another HTTPS host, or a server-local loopback HTTP service. Alloy forwards to that endpoint; it does not deploy it or assume ownership of its process. Register it before the login branch if it has an explicit `Login` callback, then add its name to the client's `MCP` grants. Static bearer authentication can use `provider.BearerToken`; public upstreams require an intentional no-op callback. See [remote registration and native client examples](../../mcp/README.md).

This does not add stdio subprocess support or automatically implement every remote service's OAuth flow. Other compatible services can use `mcp.OAuth` with their configuration, or provide `Auth`, `CheckAuth`, and `Login` callbacks for unsupported authentication mechanisms. The Alloy listener itself remains loopback-only even when the upstream is remote.

SDK tests use mock OAuth/MCP servers and cover gateway behavior and Notion authentication; the alpha node test verifies tool discovery without invoking a tool.

### Live validation: 2026-11-29

Before the generic OAuth refactor, a manual side-by-side Rex run completed Notion browser authorization, saved its managed credentials, completed ChatGPT browser authorization, and started the Alloy server. The separately launched node listed the live Notion tool catalog through Alloy, completed its native OpenAI streaming call, and exited successfully. No Notion tool was invoked and no workspace content was sent to OpenAI.

The user also saw an “Invalid MCP state” browser page, but the server received a successful Notion authorization, completed token exchange/storage, and authenticated native tool discovery worked. The cause of that browser message was not established; this does not mean every such message can be ignored. Validation covers this local account/workspace run, not all plans, remote Alloy exposure, Windows runtime behavior, or Notion write operations. Local `.env` files and managed credentials are excluded from commits.

The hosted MCP tool names and page-update behavior are described in [Notion's MCP reference](https://developers.notion.com/guides/mcp/tools-pages-reference). Older public schema snapshots using `insert_content_after` are stale for the verified hosted endpoint. The runtime-discovered schema is checked before enabling the restricted insertion adapter. This adapter is example-local; Alloy's gateway still forwards native MCP without tool wrappers.

### Live validation: 2026-11-30

A side-by-side Rex run completed explicit generic MCP OAuth and ChatGPT login, then exercised the client against the hosted endpoint. The live catalog exposed flat `insert_content` with `content` and `position`, not the stale `insert_content_after` shape. The tool definition is captured in the regression fixture without workspace data. The initial `luna` ID was rejected; `gpt-6-luna` with streaming Responses completed successfully.

The final client response identified **General Notes** as a database, listed a subset of search results, and reported appending the run log. It explicitly could not establish a complete enumeration of database rows. A separate read-only fetch returned database metadata/schema rather than the appended body, so the write was not independently confirmed by that readback. No additional write was issued to repeat validation. Workspace content was supplied to OpenAI during this workflow; none is included in the checked-in fixture or this validation record.
