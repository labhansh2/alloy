# Alloy examples

These are standalone programs, not a shipped Alloy CLI.

The Codex event relay uses the experimental [TypeScript node SDK](../sdk/typescript/README.md) directly; its native harness runner is application-owned. Other Go executables continue using the Go module below.

- [Go embedding](go-embedding/README.md): same-user discovery, native HTTP/provider/MCP calls and durable events across restart, without the CLI.
- [Alpha](alpha/README.md): current Go SDK examples for provider and MCP access, plus durable node-to-node events.
- [Native connections](native-connections/README.md): a small server declaring GitHub HTTP, AgentMail/Notion/local MCPs, and OpenAI/Gemini providers; three ordinary nodes share selected connections under separate grants.
- [CLI auth smoke](cli-auth-smoke/README.md): a CLI-composed server with OpenAI OAuth, Notion/AgentMail/browser MCP, GitHub HTTP, and minimal live-check nodes; no Go-embedded server.

Each Go executable is its own `package main`, but all Go examples remain in the root `alloy` module. There are no separate example Go modules or workspace setup steps. Run `go test ./...` from the repository root to include their tests. The Codex SDK runner retains its own package manifest and lockfile.

Alpha examples read their Alloy client token from the environment and load an optional `.env` from the working directory without overriding exported variables. Copy their `.env.example` templates for local setup. The server supports `-login`, `-listen`, and a [co-located event demo](alpha/events.md#run-two-nodes-in-the-server-process); standalone nodes take `-server` and the event publisher also takes `-message`.

Never commit credentials or runtime state. Keep upstream credentials in Alloy's managed store.
