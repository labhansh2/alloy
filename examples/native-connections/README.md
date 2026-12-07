# Native connections

One [Alloy server](server/main.go), three small node programs, overlapping real service connections. No demo framework or custom credential backend.

## Nodes and shared resources

- **[OpenAI smoke test](nodes/openai-smoke-test/main.go):** makes one plain OpenAI Responses API request—no MCP or other upstreams.
- **[Inbox review](nodes/inbox-review/main.go):** AgentMail MCP + Notion MCP + Gemini. Lists inbox metadata, reads the connected Notion identity, and optionally asks for a triage checklist.
- **[Daily brief](nodes/daily-brief/main.go):** GitHub HTTP + AgentMail MCP + Notion MCP. Combines and prints read-only account/workspace metadata.

The OpenAI smoke-test node is isolated from MCP and makes only a native Responses API request; it uses the OpenAI OAuth provider. Inbox review and daily brief share AgentMail/Notion; the daily brief also uses GitHub HTTP, and Gemini is inbox-only. Each node has a different Alloy token and explicit grants. All upstream credentials stay on the server, with one declaration/setup per connection—not per node.

These are simple read-only metadata checks, not complete release/mail automations. Model output is printed, never executed. MCP grants remain connection-wide; the programs' read-only operations are not per-tool permission enforcement.

## Setup

Run from the repository root. Merge [`.env.example`](.env.example) into your ignored `.env`; do not overwrite an existing file. Generate **three different** protected random Alloy tokens (`openssl rand -hex 32`) and set `ALLOY_OPENAI_TOKEN`, `ALLOY_INBOX_TOKEN`, and `ALLOY_BRIEF_TOKEN`. These are not upstream API keys. The server reads all three; each node uses only its own variable. A shared `.env` is local development convenience, not OS-level isolation—give deployed nodes only their own credentials.

Set up the connections you need:

```sh
go run ./examples/native-connections/server -login http/github
go run ./examples/native-connections/server -login mcp/agentmail
go run ./examples/native-connections/server -login mcp/notion
go run ./examples/native-connections/server -login provider/openai provider/google
```

OpenAI uses the existing ChatGPT browser OAuth flow, isolated to the OpenAI smoke-test node; that node makes no MCP calls. Gemini uses a managed API key entered as hidden input. AgentMail uses `https://mcp.agentmail.to/mcp` with its documented **`x-api-key`** header, not REST bearer authentication or query-string secrets. Notion uses OAuth consent. Alloy persists credentials through its default encrypted/keyring-backed store under the `native-connections` namespace. `-login` without names sets up everything; the local MCP needs no upstream login.

AgentMail is now `mcp/agentmail`, not `http/agentmail`. If you used the earlier HTTP example, run the new MCP login; existing HTTP credential records are not migrated or deleted.

Start the optional local workspace server and Alloy in separate terminals:

```sh
go run ./examples/native-connections/local-mcp
go run ./examples/native-connections/server
```

Set `ALLOY_SERVER_URL` in `.env` to Alloy's printed loopback URL. Missing upstream logins do not block startup. The local MCP defaults to port 3001; use `-port` and `LOCAL_MCP_URL` to change it. It exposes a real read-only `workspace_files` tool over its working directory. An existing replacement must support Streamable HTTP and that example tool, or you must adapt the call. Other local processes can contact this unauthenticated upstream directly.

## Run the nodes

```sh
go run ./examples/native-connections/nodes/openai-smoke-test
go run ./examples/native-connections/nodes/inbox-review
go run ./examples/native-connections/nodes/daily-brief
```

Run them independently or concurrently. The OpenAI smoke test makes one API call by default. Inbox review can optionally use Gemini; daily brief only prints its observations:

```sh
go run ./examples/native-connections/nodes/inbox-review -summarize
```

Set `OPENAI_MODEL` to a model available to your ChatGPT plan (default: `gpt-6-luna`) and `GEMINI_MODEL` to a model your Google account supports. The OpenAI smoke test sends only its prompt (default: a short greeting) and uses ChatGPT plan limits; Gemini inference may incur charges. Inbox review and daily brief do not send message bodies, read file contents, send email, or modify Notion. AgentMail uses the documented read-only `list_inboxes` tool with `limit: 5`; Notion uses `notion-get-self`.

## Tests and scope

```sh
go test -race ./examples/native-connections/...
```

Mocks live only in `_test.go` files. Tests run the three actual node programs as concurrent processes against a local test Alloy server, verify shared-service call counts and AgentMail's MCP header/tool arguments, and check both permitted and forbidden resource access for every token. Node display names cannot expand token grants.

This remains Go embedding, not a JSON server loader, node enrollment system, or sandbox. Nodes use native clients directly without idle handshake loops. Real account/OAuth consent and inference are not performed by tests; supply your own approved accounts when running live.

Sources: [AgentMail MCP](https://www.agentmail.to/docs/integrations/mcp), [AgentMail tool manifest](https://raw.githubusercontent.com/agentmail-to/agentmail-mcp/main/mcp-manifest.json), [Notion MCP](https://developers.notion.com/guides/mcp/build-mcp-client). See [Alloy service declarations](../../docs/sdk-reference/service.md) for authentication and connection limits.
