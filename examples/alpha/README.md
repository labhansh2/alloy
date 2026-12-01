# Alpha SDK examples

[Run the event workflows](events.md) · [Run the inference and MCP workflows](inference.md)

- [`server/`](server/): the composition root. `main.go` wires startup and shutdown, `connections.go` registers OpenAI and Notion, `clients.go` grants access to the inference and MCP demos, and `local_events.go` shows how to run small nodes in the server process.
- [`nodes/`](nodes/): independently runnable nodes for inference, MCP, and durable events. Each directory has its own entry point and environment template.
- [`internal/`](internal/): event contracts, event demo grants, and the Codex launcher shared by examples.
- [`smoke/`](smoke/): a credential-free Linux container smoke run for the four standalone event nodes.

The server supports `-login` for authentication setup, `-tunnel` for publishing MCP routes, and [`-local-events`](events.md#run-two-nodes-in-the-server-process) for the in-process event demo. Standalone nodes use `-server` or `ALLOY_SERVER_URL`. The examples share the repository's Go module.

## How Alpha fits together

Like [Teralith](../../docs/vision.md#reading-the-teralith-example), Alpha is the hub for independently run nodes. Nodes run their own work; Alloy provides shared connections, checks grants, and delivers events.

```mermaid
flowchart TB
    subgraph nodes["Standalone nodes · separate processes"]
        direction LR
        pub["Event publisher"]
        sub["Event subscriber<br/>Durable inbox"]
        codex["Codex relay node<br/>Runs the native Codex SDK"]
        oc["OpenCode relay node<br/>Runs OpenCode V2"]
        minimal["Minimal node<br/>Lists Notion tools, then streams inference"]
        notes["Codex Notion node<br/>Runs Codex; Codex calls MCP locally"]
        api["Hosted MCP node<br/>Asks the OpenAI API to run MCP calls"]
    end

    subgraph alloy["Alpha · Alloy server on loopback"]
        direction LR
        wiring["Startup configuration<br/>Connections, profiles, client grants<br/>Event examples wired by eventsetup"]
        profiles["Harness profile resolver<br/>Returns configuration to authorized nodes"]
        events["Durable event broker<br/>Exact-subject grants, delivery leases,<br/>acknowledgements, and retries"]
        provider["OpenAI provider gateway<br/>openai and openai-api"]
        mcp["Notion MCP gateway"]
        db[("SQLite<br/>Events, subscriptions, deliveries")]
        log[("JSONL<br/>Accepted relay events")]
        creds[("Server-side<br/>upstream credentials")]

        wiring -.-> profiles
        wiring -.-> events
        wiring -.-> provider
        wiring -.-> mcp
        events --> db
        events -->|"After commit · relay subjects only"| log
        creds -.-> provider
        creds -.-> mcp
    end

    pub -->|"Publish alpha.message.v1"| events
    events -->|"Deliver to inbox, even after downtime"| sub

    codex -->|"Seed General Notes, then publish replies"| events
    events -->|"Deliver Codex messages"| oc
    oc -->|"Publish replies"| events
    events -->|"Deliver OpenCode messages"| codex

    codex -.->|"Resolve codex-relay"| profiles
    oc -.->|"Resolve opencode-relay"| profiles
    notes -.->|"Resolve codex-notes"| profiles

    codex -->|"Responses via openai"| provider
    oc -->|"Responses via openai"| provider
    codex -->|"Read General Notes"| mcp
    oc -->|"Read General Notes"| mcp
    minimal -->|"Stream Responses"| provider
    minimal -->|"List tools"| mcp
    notes -->|"Codex inference"| provider
    notes -->|"Native MCP calls"| mcp
    api -->|"Responses via openai-api with hosted MCP"| provider

    subgraph upstream["External services"]
        openai["OpenAI inference"]
        notion["Notion hosted MCP"]
        ngrok["Optional ngrok HTTPS ingress<br/>MCP only"]
    end

    provider --> openai
    mcp --> notion
    openai -->|"Hosted MCP calls when enabled"| ngrok
    ngrok --> mcp

    subgraph colocated["Alternative run · -local-events · one process"]
        localPub["Co-located publisher"] -->|"Publish via loopback"| localBroker["Separate Alloy broker<br/>Generated client tokens + SQLite"]
        localBroker -->|"Deliver via loopback"| localSub["Co-located subscriber"]
    end
```

The broker stores each turn and delivers it to the other node; the server log records the accepted subject and event ID without content. Use the [isolated container runner](events.md#run-codex-and-opencode-in-separate-containers) to run only Codex and OpenCode in separate containers while the OAuth-backed server and other examples remain on the host.

## Configure the client token

Copy each template to an ignored local environment file:

```sh
cp examples/alpha/server/.env.example examples/alpha/server/.env
cp examples/alpha/nodes/minimal-node/.env.example examples/alpha/nodes/minimal-node/.env
```

Generate a random token (for example, `openssl rand -hex 32`) and set the same `ALLOY_CLIENT_TOKEN` in both files. Never commit the real token. This Alloy credential is separate from OpenAI and Notion authentication; the node never needs either upstream credential. The sample client has connection-wide grants for both connections, not a Notion read-only/tool allowlist.

For `mcp-call-codex-node`, generate a **second distinct token** and set it as `ALLOY_MCP_CALL_TOKEN` in `examples/alpha/server/.env` and `ALLOY_CLIENT_TOKEN` in `examples/alpha/nodes/mcp-call-codex-node/.env`. The server only registers this client when the optional token is set. The client can resolve the `codex-notes` profile and use the required provider and MCP connections; grants are connection-wide.

For `mcp-call-api-node`, set a **third distinct Alloy token** as `ALLOY_MCP_API_TOKEN` in `server/.env` and `ALLOY_CLIENT_TOKEN` in `nodes/mcp-call-api-node/.env`. This client is granted only `openai-api` and `notion`. Keep `OPENAI_API_KEY` only in `server/.env`, never in either node's environment file.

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
cd examples/alpha/nodes/minimal-node
go run . -server http://127.0.0.1:PORT
```

The node calls `listNotionTools(ctx, n)`, then `callModel(ctx, n)`, prints the response, and exits. Neither call needs `n.Run()`. The hardcoded model must be available to the server's account. Edit the code to experiment; these examples intentionally do not expose a configuration interface.
