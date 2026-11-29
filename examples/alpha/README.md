# Alpha SDK examples

Two small programs using the public Go SDK and the root Go module:

- `server/main.go`: register OpenAI and Notion's hosted MCP, grant a configured client access, and run.
- `node/main.go`: list Notion's native MCP tools through Alloy, then stream one native OpenAI Responses call using `gpt-6-luna`.

The server exposes only `-login`; the node exposes only `-server`. Provider, MCP endpoint, model, prompt, and client name are fixed in source. Credentials are not hardcoded. There is no optional handshake-only mode or model/tool execution loop. Listing tools does not execute them or send Notion content to OpenAI.

## Configure the client token

Copy each template to an ignored local environment file:

```sh
cp examples/alpha/server/.env.example examples/alpha/server/.env
cp examples/alpha/node/.env.example examples/alpha/node/.env
```

Generate a random token (for example, `openssl rand -hex 32`) and set the same `ALLOY_CLIENT_TOKEN` in both files. Never commit the real token. This Alloy credential is separate from OpenAI and Notion authentication; the node never needs either upstream credential. The sample client has connection-wide grants for both connections, not a Notion read-only/tool allowlist.

Both programs load `.env` from their **working directory**, without overriding exported variables. The commands below run inside each example directory to use its own environment file. You can instead run from the repository root with exported variables or a root-local `.env`.

## Authenticate the server

Set up the registered connections explicitly:

```sh
cd examples/alpha/server
go run . -login
```

`-login` runs Notion setup and OpenAI setup sequentially and exits. Failures are collected so one failed setup does not hide another connection's requirements; cancellation stops the sequence. The fixed method is `browser`. Notion verifies saved OAuth credentials with its token-status endpoint and reuses them if active, otherwise opens its workspace consent flow. Rerunning `-login` can therefore recover a revoked token before its local expiry. OpenAI retains its explicit browser-login behavior for eligible ChatGPT-plan access. Authorization links are also printed if automatic browser opening fails. Use the browser on the server machine: these are local loopback callbacks, not remote-browser pairing.

Both integrations store managed credentials outside the repository. Notion uses the public encrypted credential store with the explicit namespace `alpha / mcp.notion / default`; tokens, refresh rotation, and client registration stay server-side. Normal startup never opens a browser: it checks both integrations and reports outstanding requirements. An unavailable OS keyring fails closed, without a plaintext fallback.

### Notion hosted MCP

The endpoint is **`https://mcp.notion.com/mcp`**. Notion hosts it; Alloy does not launch or host a Notion MCP process. Browser OAuth uses PKCE and retains the registration for future refresh/reconnection. Reauthorization reuses its saved loopback callback port; if the port is busy, free it and retry. Notion workspace permissions and administrator policies still apply.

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

## Other remote or already-running MCP servers

The same `AddMCP(name, mcp.Config{URL, Auth, ...})` registration accepts an existing Streamable HTTP endpoint on Vercel, another HTTPS host, or a server-local loopback HTTP service. Alloy forwards to that endpoint; it does not deploy it or assume ownership of its process. Register it before the login branch if it has an explicit `Login` callback, then add its name to the client's `MCP` grants. Static bearer authentication can use `provider.BearerToken`; public upstreams require an intentional no-op callback. See [remote registration and native client examples](../../mcp/README.md).

This does not add stdio subprocess support or automatically implement every remote service's OAuth flow. Notion has its own supported integration; other services can supply `Auth`, `CheckAuth`, and `Login` callbacks. The Alloy listener itself remains loopback-only even when the upstream is remote.

SDK tests use mock OAuth/MCP servers and cover gateway behavior and Notion authentication; the alpha node test verifies tool discovery without invoking a tool.

### Live validation: 2026-11-29

A manual side-by-side Rex run completed Notion browser authorization, saved its managed credentials, completed ChatGPT browser authorization, and started the Alloy server. The separately launched node listed the live Notion tool catalog through Alloy, completed its native OpenAI streaming call, and exited successfully. No Notion tool was invoked and no workspace content was sent to OpenAI.

The user also saw an “Invalid MCP state” browser page, but the server received a successful Notion authorization, completed token exchange/storage, and authenticated native tool discovery worked. The cause of that browser message was not established; this does not mean every such message can be ignored. Validation covers this local account/workspace run, not all plans, remote Alloy exposure, Windows runtime behavior, or Notion write operations. Local `.env` files and managed credentials are excluded from commits.
