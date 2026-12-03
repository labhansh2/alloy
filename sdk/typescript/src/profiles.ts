import { protocol } from "./errors.js";
import { record, validName } from "./protocol.js";
import type { ProviderConnection, MCPConnection } from "./connections.js";

export interface CodexOptions {
  readonly model?: string;
  readonly sandboxMode?: string;
  readonly approvalPolicy?: string;
  readonly webSearchMode?: string;
  readonly disableShell?: boolean;
}

export interface OpenCodeOptions {
  readonly model: string;
  readonly api: "openai-responses" | "openai-chat-completions";
}

export type HarnessProfile = {
  readonly provider: string;
  readonly mcp: readonly string[];
} & (
  | { readonly codex: CodexOptions; readonly opencode?: never }
  | { readonly opencode: OpenCodeOptions; readonly codex?: never }
);

export interface HarnessConnection {
  readonly profile: HarnessProfile;
  readonly provider: ProviderConnection;
  readonly mcp: ReadonlyMap<string, MCPConnection>;
}

function name(value: unknown): value is string {
  return validName(value) && value !== "." && value !== "..";
}

export function parseProfile(value: unknown): HarnessProfile {
  const p = record(value);
  if (!name(p.provider) || (p.codex == null) === (p.opencode == null))
    protocol();
  const mcp: unknown = p.mcp ?? [];
  if (
    !Array.isArray(mcp) ||
    !mcp.every(name) ||
    new Set(mcp).size !== mcp.length
  )
    protocol();
  const common = { provider: p.provider, mcp: Object.freeze(mcp as string[]) };
  if (p.codex != null) {
    if (common.mcp.some((n) => n.includes("."))) protocol();
    const c = record(p.codex);
    const options: {
      model?: string;
      sandboxMode?: string;
      approvalPolicy?: string;
      webSearchMode?: string;
      disableShell?: boolean;
    } = {};
    for (const key of [
      "model",
      "sandboxMode",
      "approvalPolicy",
      "webSearchMode",
    ] as const) {
      if (c[key] !== undefined) {
        if (typeof c[key] !== "string") protocol();
        options[key] = c[key];
      }
    }
    if (c.disableShell !== undefined) {
      if (typeof c.disableShell !== "boolean") protocol();
      options.disableShell = c.disableShell;
    }
    return Object.freeze({ ...common, codex: Object.freeze(options) });
  }
  const o = record(p.opencode);
  if (
    typeof o.model !== "string" ||
    !o.model ||
    o.model.trim() !== o.model ||
    (o.api !== "openai-responses" && o.api !== "openai-chat-completions")
  )
    protocol();
  return Object.freeze({
    ...common,
    opencode: Object.freeze({ model: o.model, api: o.api }),
  });
}
