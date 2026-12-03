import { Codex } from "@openai/codex-sdk";
import { mkdtemp, mkdir, rm } from "node:fs/promises";
import { tmpdir } from "node:os";
import { join } from "node:path";
import { fileURLToPath } from "node:url";

export function codexOptions(settings, workspace) {
  return {
    env: {
      HOME: workspace,
      CODEX_HOME: join(workspace, ".codex"),
      TMPDIR: workspace,
      PATH: process.env.PATH ?? "/usr/bin:/bin",
      ALLOY_HARNESS_TOKEN: settings.token,
    },
    config: {
      model_provider: "alloy",
      model_providers: {
        alloy: {
          name: "Alloy",
          base_url: settings.providerURL,
          wire_api: "responses",
          env_key: "ALLOY_HARNESS_TOKEN",
          requires_openai_auth: false,
          supports_websockets: false,
        },
      },
      mcp_servers: Object.fromEntries(
        Object.entries(settings.mcp).map(([name, url]) => [
          name,
          { url, bearer_token_env_var: "ALLOY_HARNESS_TOKEN", required: true },
        ]),
      ),
      ...(settings.codex.disableShell && { features: { shell_tool: false } }),
    },
  };
}

// Applications may run a turn in-process; the Go example retains stdin CLI usage.
export async function runCodexTurn(settings, { signal, onEvent } = {}) {
  const workspace = await mkdtemp(join(tmpdir(), "alloy-mcp-call-"));
  const report =
    onEvent ??
    ((event) => console.error("ALLOY_EVENT:" + JSON.stringify(event)));

  try {
    await mkdir(join(workspace, ".codex"), { mode: 0o700 });
    const codex = new Codex(codexOptions(settings, workspace));
    const thread = codex.startThread({
      model: settings.codex.model,
      workingDirectory: workspace,
      skipGitRepoCheck: true,
      sandboxMode: settings.codex.sandboxMode,
      approvalPolicy: settings.codex.approvalPolicy,
      webSearchMode: settings.codex.webSearchMode,
    });
    const streamed = await thread.runStreamed(settings.prompt, {
      signal: signal
        ? AbortSignal.any([signal, AbortSignal.timeout(300_000)])
        : AbortSignal.timeout(300_000),
    });
    let finalResponse = "";
    let completedCalls = 0;
    const shownText = new Map();

    for await (const event of streamed.events) {
      if (event.type === "turn.failed") {
        throw new Error(event.error.message);
      }

      const item = event.item;
      if (!item) continue;

      if (item.type === "mcp_tool_call") {
        if (event.type === "item.started" || event.type === "item.completed") {
          report({
            type: "tool",
            server: item.server,
            tool: item.tool,
            status: item.status,
          });
        }
        if (event.type === "item.completed" && item.status === "completed")
          completedCalls++;
      }

      if (item.type === "agent_message" && event.type !== "item.started") {
        const previous = shownText.get(item.id) ?? "";
        const delta = item.text.startsWith(previous)
          ? item.text.slice(previous.length)
          : "";
        if (delta) report({ type: "text", text: delta });
        shownText.set(item.id, item.text);
        finalResponse = item.text;
      }
    }

    console.error(`Completed MCP calls: ${completedCalls}`);
    return finalResponse;
  } finally {
    await rm(workspace, { recursive: true, force: true });
  }
}

async function main() {
  let input = "";
  for await (const chunk of process.stdin) input += chunk;
  const settings = JSON.parse(input);
  const abort = new AbortController();
  const stop = () => abort.abort();
  process.on("SIGINT", stop);
  process.on("SIGTERM", stop);
  try {
    console.log(await runCodexTurn(settings, { signal: abort.signal }));
  } catch (error) {
    const message = error instanceof Error ? error.message : String(error);
    console.error(message.replaceAll(settings.token, "[redacted]"));
    process.exitCode = 1;
  } finally {
    process.off("SIGINT", stop);
    process.off("SIGTERM", stop);
  }
}

if (process.argv[1] === fileURLToPath(import.meta.url)) {
  main().catch(() => {
    console.error("Codex SDK run failed; no fallback was attempted.");
    process.exitCode = 1;
  });
}
