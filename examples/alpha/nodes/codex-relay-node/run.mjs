import { existsSync } from "node:fs";
import { AlloyNode } from "../../../../sdk/typescript/dist/index.js";
import { runCodexTurn } from "../mcp-call-codex-node/run.mjs";
import { runRelay } from "./relay.mjs";

if (existsSync(".env")) process.loadEnvFile(".env");

const args = process.argv.slice(2);
const serverFlag = args.findIndex(
  (arg) => arg === "-server" || arg === "--server",
);
const abort = new AbortController();
const stop = () => abort.abort();
process.on("SIGINT", stop);
process.on("SIGTERM", stop);

try {
  // Example-specific runtime policy. The core SDK never reads process.env.
  // Refuse proxy-enabled launches rather than sending a local Alloy token to a proxy.
  if (
    [
      "HTTP_PROXY",
      "HTTPS_PROXY",
      "ALL_PROXY",
      "http_proxy",
      "https_proxy",
      "all_proxy",
      "NODE_USE_ENV_PROXY",
    ].some((key) => process.env[key])
  ) {
    throw new Error(
      "Run this local example with proxy environment variables unset",
    );
  }
  const n = new AlloyNode({
    name: "codex-relay-node",
    serverURL:
      serverFlag >= 0 ? args[serverFlag + 1] : process.env.ALLOY_SERVER_URL,
    clientToken: process.env.ALLOY_CLIENT_TOKEN,
    fetch: globalThis.fetch.bind(globalThis),
  });
  const resolved = await n.harnessProfile("codex-relay", {
    signal: abort.signal,
  });
  if (!resolved.profile.codex) throw new Error("A Codex profile is required");
  const settings = {
    providerURL: resolved.provider.baseURL,
    token: resolved.provider.token,
    mcp: Object.fromEntries(
      [...resolved.mcp].map(([name, connection]) => [name, connection.url]),
    ),
    codex: resolved.profile.codex,
  };
  const turn = (prompt, signal) =>
    runCodexTurn(
      { ...settings, prompt },
      {
        signal: AbortSignal.any([signal, AbortSignal.timeout(120_000)]),
        onEvent: (event) => {
          if (event.type === "text") process.stderr.write(event.text);
          if (event.type === "tool")
            console.error(
              `\n[codex] ${event.server}.${event.tool} (${event.status})`,
            );
        },
      },
    );
  await runRelay(n, turn, {
    signal: abort.signal,
    start: args.includes("-start") || args.includes("--start"),
  });
} catch {
  // Neither native errors nor abort reasons are guaranteed safe to log.
  if (!abort.signal.aborted) {
    console.error(
      "Codex relay failed; check configuration, grants, runtime proxy policy and upstream availability. No fallback was attempted.",
    );
    process.exitCode = 1;
  }
} finally {
  process.off("SIGINT", stop);
  process.off("SIGTERM", stop);
}
