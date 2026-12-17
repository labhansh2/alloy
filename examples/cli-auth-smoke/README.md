# CLI-auth smoke example

Use Sign in with ChatGPT to run one OpenAI Responses request from an ordinary
Go node. Alloy manages the browser login and keeps the OpenAI tokens on the
server. The example server also includes optional MCP and GitHub checks.

## Build the server from scratch

Run from the repository root. Install this checkout with `go install ./cmd/alloy`
and make sure `alloy` is on your `PATH`. The path passed to `alloy create` is
the parent directory: Alloy creates the server and writes its generated
`server.json` under `examples/cli-auth-smoke/cli-auth-smoke/`. The commands
stop the empty server while adding resources, then start it with the complete
configuration.

Use a fresh server named `cli-auth-smoke`, which the smoke nodes expect. The
name must be unregistered in your Alloy home and the target server directory
must not already exist.

```sh
alloy create ./examples/cli-auth-smoke --clean --name cli-auth-smoke
alloy cli-auth-smoke stop

alloy cli-auth-smoke providers add openai \
  --name openai-oauth --auth openai_siwc --verify-method GET --verify-path models

alloy cli-auth-smoke mcps add notion \
  --endpoint https://mcp.notion.com/mcp
alloy cli-auth-smoke mcps add agentmail \
  --endpoint https://mcp.agentmail.to/mcp \
  --auth api_key --header X-API-Key --setup-url https://console.agentmail.to
alloy cli-auth-smoke mcps add drive \
  --endpoint https://drivemcp.googleapis.com/mcp/v1 \
  --auth mcp_oauth --issuer https://accounts.google.com \
  --scope https://www.googleapis.com/auth/drive.readonly
alloy cli-auth-smoke mcps add browse \
  --endpoint http://127.0.0.1:8765/mcp --auth none

alloy cli-auth-smoke http add github \
  --endpoint https://api.github.com \
  --auth api_key --header Authorization \
  --setup-url https://github.com/settings/personal-access-tokens

alloy cli-auth-smoke start
```

## Run the OpenAI smoke test

```sh
alloy cli-auth-smoke login openai-oauth
go run ./examples/cli-auth-smoke/nodes/openai
```

OpenAI login opens the browser for consent and checks access to the model catalog.

The node resolves the same-user Alloy binding, selects the first visible model
in the signed-in account's catalog, and prompts for a short greeting. Set
`OPENAI_MODEL` or pass `-model` to choose a catalog slug. The smoke test succeeds
when OpenAI returns text and the stream emits `response.completed`. No MCP or
GitHub login is needed for this test.

## Optional MCP and GitHub checks

To test `browse`, start the local stdio-to-HTTP bridge in a separate terminal.
It requires Node.js 20+ and the OpenCode `browse` command on `PATH`:

```sh
npx -y supergateway@4.5.0 \
  --stdio "browse mcp" \
  --outputTransport streamableHttp \
  --host 127.0.0.1 --port 8765
```

The MCP node calls Notion's `notion-get-self`, lists up to five AgentMail
inboxes, lists metadata for up to one recent Drive file, and discovers the
browser MCP tools. Notion uses browser consent, AgentMail uses a managed API
key, and the loopback bridge needs no upstream credential.

Drive is bound to Google's OAuth metadata and the read-only Drive scope. Google
does not expose dynamic client registration and requires a pre-registered OAuth
client with a client secret and the AI-powered agent setting. The current MCP
OAuth flow supports public clients and same-origin issuer endpoints, so Drive
login is not yet supported; the Drive call will fail until that setup exists.

```sh
alloy cli-auth-smoke login notion
alloy cli-auth-smoke login agentmail
go run ./examples/cli-auth-smoke/nodes/mcp
```

The GitHub node reads `/user`. Supply a token accepted by that endpoint at
the hidden login prompt:

```sh
alloy cli-auth-smoke login github
go run ./examples/cli-auth-smoke/nodes/github
```

## Stop the server

```sh
alloy cli-auth-smoke stop
```

Stopping retains credentials and local state. The server's same-user access
mode lets processes running as the same OS user use its configured grants.

## Observed live checks

An earlier run verified GitHub `/user`, Notion `notion-get-self`, AgentMail
`list_inboxes`, and browser tool discovery. That run's generic OpenAI OAuth
grant was rejected on both the model catalog and Responses. Live inference
through the replacement SIWC flow has not yet been verified.
