# Alloy examples

These are standalone programs, not a shipped Alloy CLI.

- [Alpha](alpha/README.md): current Go SDK examples for provider and MCP access, plus durable node-to-node events.

Each Go executable is its own `package main`, but all Go examples remain in the root `alloy` module. There are no separate example Go modules or workspace setup steps. Run `go test ./...` from the repository root to include their tests. The Codex SDK runner retains its own package manifest and lockfile.

Alpha examples read their Alloy client token from the environment and load an optional `.env` from the working directory without overriding exported variables. Copy their `.env.example` templates for local setup. The server supports `-login`, `-tunnel`, and a [co-located event demo](alpha/events.md#run-two-nodes-in-the-server-process); standalone nodes take `-server` and the event publisher also takes `-message`.

Never commit credentials or runtime state. Keep upstream credentials in Alloy's managed store.
