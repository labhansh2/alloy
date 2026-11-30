import assert from "node:assert/strict";
import test from "node:test";
import { codexOptions } from "./run.mjs";

test("Codex uses Alloy connections without inheriting host auth or MCP config", () => {
  const options = codexOptions(
    {
      providerURL: "http://127.0.0.1:1234/provider/",
      providerToken: "provider-token",
      mcpURL: "http://127.0.0.1:1234/mcp",
      mcpToken: "mcp-token",
    },
    "/private/test-workspace",
  );
  assert.equal(options.config.model_provider, "alloy");
  assert.equal(
    options.config.model_providers.alloy.requires_openai_auth,
    false,
  );
  assert.equal(options.config.model_providers.alloy.supports_websockets, false);
  assert.equal(
    options.config.model_providers.alloy.env_key,
    "ALLOY_PROVIDER_TOKEN",
  );
  assert.equal(
    options.config.mcp_servers.notion.url,
    "http://127.0.0.1:1234/mcp",
  );
  assert.equal(
    options.config.mcp_servers.notion.bearer_token_env_var,
    "ALLOY_MCP_TOKEN",
  );
  assert.equal(options.config.mcp_servers.notion.required, true);
  assert.equal(options.config.features.shell_tool, false);
  assert.equal(options.env.ALLOY_PROVIDER_TOKEN, "provider-token");
  assert.equal(options.env.ALLOY_MCP_TOKEN, "mcp-token");
  assert.equal(options.env.CODEX_HOME, "/private/test-workspace/.codex");
  assert.equal(options.env.OPENAI_API_KEY, undefined);
  assert.equal(options.env.CODEX_API_KEY, undefined);
  assert.ok(!JSON.stringify(options.config).includes("provider-token"));
  assert.ok(!JSON.stringify(options.config).includes("mcp-token"));
});
