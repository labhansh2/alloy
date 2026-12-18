package main

const authorHelp = `Alloy capability authoring

  alloy catalog [--json]                      supported, not auto-configured
  alloy providers add openai [--name work] [--server name]
  alloy providers add <preset> [--name alias]  see alloy catalog
  alloy providers add local --endpoint http://127.0.0.1:8080/v1 --auth none
  alloy resources add personal --use alloy.openai
  alloy http add github --endpoint https://api.github.com --auth api_key --header Authorization
  alloy mcps add notion --endpoint https://mcp.notion.com/mcp
  alloy <group> update <name> [options]
  alloy <group> remove <name>
  alloy <group> list
  alloy <group> inspect <name>

Groups: resources, providers, http, mcps, auth-profiles, harness-profiles.
Use --server <name> when several servers exist, or alloy <server> <group> ...
Edits validate before saving. Running servers restart to apply; stopped servers
stay stopped. Identical add/update is a no-op. No login is initiated by editing.
Removal never cascades through dependencies or deletes saved credentials.

Resource options:
  --use <alloy.preset> | --kind provider|http|mcp [--adapter <provider>]
  --endpoint <url> --timeout 30s --max-request-bytes 1048576
  --max-concurrent-requests 0..1024 (0 selects 32 for HTTP/providers, 64 for MCP)
  --auth api_key|oauth|openai_siwc|mcp_oauth|native|none
  --auth-profile <name> --source managed|environment --env <VARIABLE_NAME>
  --header <name> --setup-url <url>
  --issuer <url> --client-id <public-id> --redirect-url <loopback-url>
  --authorization-url <url> --token-url <url> --resource <url>
  --resource-metadata-url <url> --introspection-url <url>
  --scope <scope> (repeatable) --clear-scopes --identity-field <field> (repeatable)
  HTTP/providers: --set-header NAME=VALUE --strip-header NAME --strip-query NAME
    (repeatable; each supplied field replaces that field's previous collection)
  --clear-set-headers --clear-strip-headers --clear-strip-query
  --verify-path <relative-path> --verify-method GET|HEAD --clear-verify
Selecting --auth replaces the entire auth variant; omitted settings retain
their current values on update. --env names a variable, never a secret value.
Static headers must be nonsecret and cannot set authority or transport controls.
Secret values, commands and raw JSON options are not accepted.

Shared authentication:
  alloy auth-profiles add work --auth api_key
  alloy providers add openai --name work --auth-profile work

Harness profiles (configuration only, never process launch):
  alloy harness-profiles add research --harness codex --provider work --mcp notion
  alloy harness-profiles add coding --harness opencode --provider work --model <id> --api openai-responses
  --harness codex|opencode --provider <resource> --mcp <resource> (repeatable)
  --model <id> --api openai-responses|openai-chat-completions --clear-mcp
  Codex: --sandbox-mode <mode> --approval-policy <policy> --web-search-mode <mode>
         --disable-shell | --enable-shell

All commands support --json. JSON mode never opens browsers or prompts.
Use login/logout separately; configuration is not authentication or upstream readiness.
New servers include provider and codex/opencode profile defaults, without login.
Use alloy create --clean to start empty, then add only the capabilities you want.
`
