# CLI-auth smoke example

This example tests a CLI-composed Alloy server and ordinary Go nodes. There is
no Go server registration or embedded server: `alloy` creates and manages the
server from the commands below. It intentionally excludes events, harnesses,
and unrelated application logic.

The connections are OpenAI with Sign in with ChatGPT,
Notion MCP, AgentMail MCP, a browser MCP, and GitHub's REST API. The nodes make
small requests: OpenAI returns a short greeting, the MCP node calls the
read-only Notion identity and AgentMail inbox-list tools and lists browser MCP
tools, and the GitHub node reads `/user`.

## Create and configure the server

Run from the repository root. Install this checkout's CLI first if needed.
The positional path is Alloy's custom server parent directory: this command
creates the CLI-managed server at
`examples/cli-auth-smoke/cli-auth-smoke/` instead of `~/.alloy/cli-auth-smoke/`.

```sh
go install ./cmd/alloy
alloy create ./examples/cli-auth-smoke --clean --name cli-auth-smoke

alloy cli-auth-smoke providers add openai \
  --name openai-oauth --auth openai_siwc --verify-path models

alloy cli-auth-smoke mcps add notion \
  --endpoint https://mcp.notion.com/mcp
alloy cli-auth-smoke mcps add agentmail \
  --endpoint https://mcp.agentmail.to/mcp \
  --auth api_key --header X-API-Key \
  --setup-url https://console.agentmail.to
alloy cli-auth-smoke mcps add browse \
  --endpoint http://127.0.0.1:8765/mcp --auth none
alloy cli-auth-smoke http add github \
  --endpoint https://api.github.com \
  --auth api_key --header Authorization \
  --setup-url https://github.com/settings/personal-access-tokens
```

The provider and connection commands below configure that same server by name;
no `server.json` import or separate configuration workflow is needed.

### Bridge the local browser MCP

The OpenCode config on this machine declares `browse` as a local command:
`browse mcp` (stdio), not as a hosted URL. Alloy's MCP registration accepts
Streamable HTTP endpoints; it does not launch OpenCode's local stdio process.
Run the same local MCP through a loopback-only stdio-to-HTTP bridge in another
terminal:

```sh
npx -y supergateway@4.5.0 \
  --stdio "browse mcp" \
  --outputTransport streamableHttp \
  --host 127.0.0.1 --port 8765
```

This requires Node.js 20+ and the `browse` command from OpenCode's MCP
configuration on `PATH`. Keep the bridge running while testing. It is bound to
loopback and needs no separate key for this same-user smoke test. The Alloy
server's `browse` resource points at that bridge; `--auth none` is explicit
because this local bridge has no upstream credential challenge. This tests the
configured `anamoly/browse` tools through the exact local stdio command
OpenCode uses, without making a second browser MCP implementation.

Log in explicitly. OpenAI and Notion use browser consent; AgentMail and GitHub
use hidden key input. The GitHub token needs permission to read the authenticated
user. For AgentMail, use an API key accepted by its MCP service.

```sh
alloy cli-auth-smoke login openai-oauth
alloy cli-auth-smoke login notion
alloy cli-auth-smoke login agentmail
alloy cli-auth-smoke login github
alloy cli-auth-smoke start
```

The example's OpenAI login is `alloy cli-auth-smoke login openai-oauth`; the
other login commands are only needed for their own node checks. If upgrading an
existing installation of this example, log out of `openai-oauth` under the old
definition before applying the new one. SIWC needs fresh consent and does not
reuse a generic OAuth token. Login verifies model-catalog access; the node
checks inference through `response.completed`.

## Run the nodes

The CLI-managed server binds its normal local address. `ServerName` resolves its
private same-user binding; no server URL, client token, `.env`, or Go server
binary is needed by these nodes.

```sh
go run ./examples/cli-auth-smoke/nodes/openai
go run ./examples/cli-auth-smoke/nodes/mcp
go run ./examples/cli-auth-smoke/nodes/github
```

The OpenAI node selects the first visible model in the signed-in account's
catalog by default. Use `OPENAI_MODEL` or `-model` to choose a catalog slug.

The MCP node uses only read operations: `notion-get-self`, AgentMail's
`list_inboxes` with a limit of five, and tool discovery for `browse`. Tool
discovery does not execute a browser action. Review the selected browse server's
tools before adding any calls; browser tools can navigate sites or change state.

These CLI-managed capabilities use same-user access: any process running as the
same OS user can use the server's configured grants. This example does not test
per-node isolation. Do not expose the CLI server or its private binding to other
users or remote hosts.

Stop the server when finished; this retains its credentials and local state:

```sh
alloy cli-auth-smoke stop
```

CLI deletion removes the server's managed definition and local credentials;
deleting local credentials does not revoke upstream OAuth grants or API keys.

## Observed live checks

In an earlier run, GitHub `/user`, Notion `notion-get-self`, AgentMail
`list_inboxes`, and browse tool discovery succeeded. That run used a generic
OpenAI OAuth grant: models returned HTTP 403 for missing `api.model.read` and
Responses returned HTTP 401 for missing `api.responses.write`. Those results do
not establish SIWC account eligibility or live inference.
