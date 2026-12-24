import { invalid, protocol } from "./errors.js";

/** Snapshot shared with Go through sdk/protocol/v1.json and its Go drift test. */
export const wire = Object.freeze({
  httpPrefix: "/alloy/http/",
  providerPrefix: "/alloy/providers/",
  mcpPrefix: "/v1/mcp/",
  publicEndpointHeader: "Alloy-MCP-Endpoint",
  profilePrefix: "/v1/harness/profiles/",
  publishPath: "/v1/events",
  subscribePath: "/v1/events/subscriptions",
  claimPath: "/v1/events/subscriptions/claim",
  finishPath: "/v1/events/subscriptions/finish",
  maxPayloadBytes: 512 << 10,
  maxProfileBytes: 64 << 10,
  pollMilliseconds: 10_000,
  leaseMilliseconds: 300_000,
});

export function validName(value: unknown): value is string {
  return (
    typeof value === "string" &&
    value.length >= 1 &&
    value.length <= 128 &&
    !/[^a-zA-Z0-9_.-]/.test(value)
  );
}

export function resourceName(value: unknown): asserts value is string {
  if (!validName(value) || value === "." || value === "..") {
    invalid("Invalid Alloy resource name");
  }
}

export function eventName(value: unknown): asserts value is string {
  if (
    !validName(value) ||
    !/^[a-zA-Z0-9_-]+(?:\.[a-zA-Z0-9_-]+)*$/.test(value)
  ) {
    invalid("Invalid Alloy event or subscription name");
  }
}

function loopback(host: string): boolean {
  if (host === "host.docker.internal") return true;
  if (
    /^127\.(?:0|[1-9]\d{0,2})\.(?:0|[1-9]\d{0,2})\.(?:0|[1-9]\d{0,2})$/.test(
      host,
    )
  ) {
    return host.split(".").every((part) => Number(part) <= 255);
  }
  if (!host.startsWith("[")) return false;
  try {
    const normalized = new URL(`http://${host}`).hostname;
    return (
      normalized === "[::1]" ||
      /^\[::ffff:7f[0-9a-f]{2}:[0-9a-f]{1,4}\]$/.test(normalized)
    );
  } catch {
    return false;
  }
}

export function serverURL(value: string): string {
  // Validate the original spelling: WHATWG URL would normalize 127.1, octal IPs,
  // dot segments and missing/default ports before we could reject them.
  const match =
    /^(https?):\/\/(\[[0-9a-fA-F:.]+\]|[a-zA-Z0-9._-]+)(?::(\d+))?\/?$/.exec(
      value,
    );
  if (
    !match ||
    match[0] !== value ||
    (match[1] === "http" && (!loopback(match[2]!) || !match[3])) ||
    (match[3] !== undefined &&
      (Number(match[3]) < 1 || Number(match[3]) > 65535))
  ) {
    invalid(
      "Expected an HTTPS server origin or local HTTP with an explicit port",
    );
  }
  try {
    return new URL(value).origin;
  } catch {
    return invalid("Invalid Alloy server URL");
  }
}

export function publicEndpoint(value: string | null): string {
  if (!value || value.includes("?") || value.includes("#")) protocol();
  try {
    const url = new URL(value);
    if (
      url.protocol !== "https:" ||
      !url.hostname ||
      url.username ||
      url.password
    )
      protocol();
    return url.href;
  } catch {
    return protocol();
  }
}

export function record(value: unknown): Record<string, unknown> {
  if (!value || typeof value !== "object" || Array.isArray(value)) protocol();
  return value as Record<string, unknown>;
}
