# Alpha inference and MCP workflows

See the [alpha server setup](README.md#authenticate-the-server) before running these nodes.

## Publish MCP through ngrok

For hosted execution, configure the [two separate credentials](README.md#configure-the-client-token) and start the server:

```sh
cd examples/alpha/server
go run . -listen 127.0.0.1:8080
```

In another terminal, run your installed and authenticated ngrok CLI:

```sh
ngrok http http://127.0.0.1:8080 --inspect=false
```

This forwards **the entire server**, including health and handshake routes. Use a dedicated scoped server, never a same-user listener. The TLS operator can see credentials and traffic. To limit the proxy to this example, allow only `/v1/mcp/notion` and `/v1/mcp/notion/http`.

In `nodes/mcp-call-api-node/.env`, set `ALLOY_SERVER_URL=http://127.0.0.1:8080` and `ALLOY_HOSTED_MCP_ORIGIN` to the trusted HTTPS origin printed by ngrok. Update it whenever the URL changes. Stop ngrok separately when finished.

### Run Codex with Notion MCP

The two examples use different MCP execution paths:

```mermaid
flowchart LR
    subgraph local[Local MCP with Codex]
        C[Codex SDK on node] -->|local MCP via Alloy token| G[Alloy MCP gateway]
        C -->|inference via Alloy token| P[Alloy provider gateway]
    end
    G --> N[Notion hosted MCP]
    P --> O[OpenAI API inference]

    subgraph hosted[API key with hosted MCP]
        A[OpenAI API on node] -->|hosted MCP over HTTPS + Alloy token| T[External HTTPS proxy]
        A -->|inference via Alloy token| Q[Alloy API provider gateway]
    end
    T --> N
    Q --> R[OpenAI API inference]
```

In both paths, Alloy checks each caller's token and connection grants, then forwards MCP requests using server-owned Notion credentials. Notion executes the tools; the model/inference provider is separate. Codex manages local MCP discovery and tool execution in the first path. OpenAI's hosted MCP integration uses the external HTTPS origin in the second path.

The Go node calls `n.HarnessProfile(ctx, "codex-notes")` and passes the profile's native options and resolved connections to a small JavaScript runner over stdin. The runner uses `@openai/codex-sdk` to start one thread and print `result.finalResponse`. Codex handles discovery and calls Notion's tools through Alloy.

Install the runner dependency once (Node.js 22+ and pnpm are needed), then run:

```sh
cd examples/alpha/nodes/mcp-call-codex-node
pnpm install --frozen-lockfile
go run . -server http://127.0.0.1:PORT
```

Run from this directory so the launcher can find `run.mjs` and the ignored client `.env`. Only the usual `ALLOY_SERVER_URL` and `ALLOY_CLIENT_TOKEN` are needed. No copied OpenAI login, API key, MCP URL, or separate MCP token is required.

Inference still goes through Alloy using the server's OpenAI API key. MCP requests go through Alloy's local gateway using the node's existing Alloy token. The token stays in local runner/CLI processes and is not included in the model prompt. Notion credentials remain server-side.

The runner uses a fresh temporary HOME, CODEX_HOME, and working directory, without ambient Codex auth/config. It disables shell tools and web search, uses a read-only filesystem sandbox, asks only to read General Notes, and removes its temporary session data on exit. This does not enforce read-only Notion access: the Alloy grant remains connection-wide, and Codex can see the registered Notion tools. Inference receives retrieved Notion content. The deadline is five minutes. The runner prints a completed-MCP-call count alongside the final answer.

In earlier testing with the former browser-login implementation, a direct Responses request with `type: "mcp"` was rejected with HTTP 400, `Unsupported tool type: mcp`. [OpenAI's plan-OAuth limitations](https://developers.openai.com/siwc/token-sharing-open-source/preview-limitations) explicitly exclude hosted MCP/connectors while permitting Codex-managed local MCP tools. The Codex example therefore uses local MCP execution. The separate API-key example below exercises the direct hosted-MCP path instead; neither silently falls back to the other.

### Run OpenAI API with hosted Notion MCP

Set `OPENAI_API_KEY` on the server and follow the [proxy setup](#publish-mcp-through-ngrok). In another terminal:

```sh
cd examples/alpha/nodes/mcp-call-api-node
go run . -server http://127.0.0.1:PORT
```

The node resolves `openai-api` locally. A second node uses the external origin and `ALLOY_HOSTED_MCP_TOKEN` to resolve `MCP(ctx, "notion")`. The Responses request gives OpenAI that HTTPS endpoint and the Notion-only token. The provider token stays with the local client.

The prompt asks to find General Notes and read its metadata without modifying anything. `require_approval: "never"` allows OpenAI to execute tools without an approval round trip; this is not an enforced read-only grant. OpenAI receives retrieved content. Upstream Notion credentials remain server-side. A failed MCP access check stops the example before inference. The request has a one-minute deadline and uses no automatic SDK retries. Both current workflows use the OpenAI API.

## Other remote or already-running MCP servers

The same `AddMCP(name, mcp.Config{...})` registration accepts an existing Streamable HTTP endpoint on Vercel, another HTTPS host, or a server-local loopback HTTP service. Alloy forwards to that endpoint; it does not deploy it or assume ownership of its process. Select `Auth` explicitly, register the connection before `LoginAuth`/`Run`, and grant its name through the client's `MCP` list. Fixed bearer credentials use `service.APIKey{Header: "Authorization", Source: service.Environment("MCP_TOKEN")}`; public upstreams use `service.NoAuth{}`. See [remote registration and native client examples](../../mcp/README.md).

For a local subprocess in Go, use the [stdio declaration](../../mcp/README.md#run-a-stdio-server-from-go). Other compatible services can use `mcp.Authorization` on `mcp.Config.Auth`, or inject a trusted `service.Driver` for unsupported authentication mechanisms. The default Alloy listener stays on loopback regardless of the upstream address.

SDK tests use mock OAuth/MCP servers and cover gateway behavior and Notion authentication; the alpha node test verifies tool discovery without invoking a tool.

### Live validation: 2026-11-29

Before the generic OAuth refactor, a manual side-by-side Rex run completed Notion browser authorization, saved its managed credentials, completed ChatGPT browser authorization, and started the Alloy server. The separately launched node listed the live Notion tool catalog through Alloy, completed its native OpenAI streaming call, and exited successfully. No Notion tool was invoked and no workspace content was sent to OpenAI.

The user also saw an “Invalid MCP state” browser page, but the server received a successful Notion authorization, completed token exchange/storage, and authenticated native tool discovery worked. The cause of that browser message was not established; this does not mean every such message can be ignored. Validation covers this local account/workspace run, not all plans, remote Alloy exposure, Windows runtime behavior, or Notion write operations. Local `.env` files and managed credentials are excluded from commits.

The hosted MCP tool names and page-update behavior are described in [Notion's MCP reference](https://developers.notion.com/guides/mcp/tools-pages-reference). The earlier local insertion adapter has been removed; the example now delegates MCP to the local Codex SDK.

### Live validation: 2026-11-30

A side-by-side Rex run completed explicit generic MCP OAuth and ChatGPT login, then exercised the client against the hosted endpoint. The live catalog exposed flat `insert_content` with `content` and `position`, not the stale `insert_content_after` shape. This was validation of the earlier local function-call implementation, which has since been removed. The initial `luna` ID was rejected; `gpt-6-luna` with streaming Responses completed successfully.

The final client response identified **General Notes** as a database, listed a subset of search results, and reported appending the run log. It explicitly could not establish a complete enumeration of database rows. A separate read-only fetch returned database metadata/schema rather than the appended body, so the write was not independently confirmed by that readback. No additional write was issued to repeat validation. Workspace content was supplied to OpenAI during this workflow; none is included in the checked-in fixture or this validation record.

### Codex SDK validation: 2026-11-30

This historical run used the former ChatGPT browser-login implementation. After server login in Rex, the Codex SDK runner completed using Alloy-provided inference and MCP settings, with a fresh temporary Codex home and no copied upstream credentials. A follow-up read-only run recorded **three completed native MCP calls**. No API key or hosted Responses MCP tool was used; Codex managed the local tool loop. The responses identified General Notes as a database; one listed discovered entries and another asked which entry to read, so these runs do not establish a complete enumeration. The prompts requested no changes, and the final responses reported none. No workspace content is included in the checked-in validation notes. This is not live validation of the current API-key-backed path.

### API-key hosted MCP validation: 2026-11-30

The hosted example has not been verified live with OpenAI and Notion.
