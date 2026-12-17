# CLI-auth smoke example

Use Sign in with ChatGPT to run one OpenAI Responses request from an ordinary
Go node. Alloy manages the browser login and keeps the OpenAI tokens on the
server. The same [server definition](cli-auth-smoke/server.json) includes
optional MCP and GitHub checks.

## Run the OpenAI smoke test

For a fresh setup, run these commands from the repository root:

```sh
go install ./cmd/alloy
alloy create --clean --name cli-auth-smoke
alloy cli-auth-smoke configure ./examples/cli-auth-smoke/cli-auth-smoke/server.json
alloy cli-auth-smoke apply
alloy cli-auth-smoke login openai-oauth
go run ./examples/cli-auth-smoke/nodes/openai
```

If `cli-auth-smoke` already exists, skip `create`. If its `openai-oauth` alias
still uses the old generic `oauth` driver, run
`alloy cli-auth-smoke logout openai-oauth` under the old definition before
configuring and applying the new one. SIWC needs its own consent.

The definition selects `openai_siwc` for `openai-oauth` and verifies the model
catalog at login. For a CLI-authored server, the equivalent provider command is:

```sh
alloy cli-auth-smoke providers add openai \
  --name openai-oauth --auth openai_siwc --verify-path models
```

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
inboxes, and discovers the browser MCP tools. Notion uses browser consent,
AgentMail uses a managed API key, and the loopback bridge needs no upstream
credential.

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
