// Runs unchanged on Node, Bun and Deno. Runtime/environment access is test-only.
import assert from "node:assert/strict";
import { readFile } from "node:fs/promises";
import OpenAI from "openai";
import { Client } from "@modelcontextprotocol/sdk/client/index.js";
import { StreamableHTTPClientTransport } from "@modelcontextprotocol/sdk/client/streamableHttp.js";
import { AlloyNode, AlloyError } from "../dist/index.js";

const env = (name) =>
  globalThis.Deno
    ? globalThis.Deno.env.get(name)
    : globalThis.process.env[name];
const settings = JSON.parse(env("ALLOY_TEST_SETTINGS"));
const http = JSON.parse(
  await readFile(new URL("../../protocol/http.json", import.meta.url), "utf8"),
);
const runtime = globalThis.Deno
  ? `deno ${Deno.version.deno}`
  : globalThis.Bun
    ? `bun ${Bun.version}`
    : `node ${process.versions.node}`;
const check = (condition, message) => {
  if (!condition) throw new Error(message);
};
const control = async (path) => {
  const r = await fetch(settings.controlURL + path, {
    headers: { Authorization: `Bearer ${settings.tokens.control}` },
    signal: AbortSignal.timeout(5000),
  });
  check(r.ok, "fixture control failed");
  return r.json();
};
async function until(fn) {
  const end = Date.now() + 5000;
  while (Date.now() < end) {
    if (await fn()) return;
    await new Promise((r) => setTimeout(r, 20));
  }
  throw new Error("fixture condition timed out");
}
async function rejects(operation, code, status) {
  try {
    await operation();
  } catch (e) {
    check(
      e instanceof AlloyError &&
        e.code === code &&
        (status === undefined || e.status === status),
      "wrong error category",
    );
    check(
      !Object.values(settings.tokens).some((t) => String(e).includes(t)),
      "credential leaked in error",
    );
    return;
  }
  throw new Error("operation unexpectedly succeeded");
}
const makeNode = (name) =>
  new AlloyNode({
    name: `typescript-${name}`,
    serverURL: settings.serverURL,
    clientToken: settings.tokens[name],
    fetch: globalThis.fetch.bind(globalThis),
  });
const worker = makeNode("worker");
const sender = makeNode("sender");
const denied = makeNode("denied");
const passed = [];
const pass = (name) => {
  passed.push(name);
  console.log(`ok: ${name}`);
};

// Both native SDKs receive Alloy credentials only, not the fixture upstream key.
const p = await worker.provider("fixture");
const openai = new OpenAI({
  baseURL: p.baseURL,
  apiKey: p.token,
  fetch: p.fetch,
  maxRetries: 0,
});
const response = await openai.responses.create({
  model: "fixture-model",
  input: "hello",
});
check(
  response.id === "resp_fixture" && response.output_text === "fixture reply",
  "native OpenAI response changed",
);
const raw = await p.fetch(p.baseURL + "check", {
  headers: { Cookie: "ambient", "X-Api-Key": "caller" },
});
check(
  raw.ok && !raw.headers.has("set-cookie"),
  "provider credential/cookie boundary failed",
);
await raw.body.cancel();
const rate = await p.fetch(p.baseURL + "rate-limit");
check(rate.status === 429, "native rate limit changed");
await rate.body.cancel();
const redir = await p.fetch(p.baseURL + "redirect");
check(redir.status === 502, "provider upstream redirect was followed");
await redir.body.cancel();
pass("native OpenAI SDK, credential separation, errors and redirects");

for (const name of ["notes", "local-notes"]) {
  const m = await worker.mcp(name);
  const client = new Client({ name: "typescript-conformance", version: "1" });
  const transport = new StreamableHTTPClientTransport(new URL(m.url), {
    fetch: m.fetch,
  });
  await client.connect(transport);
  try {
    const tools = await client.listTools();
    check(
      tools.tools.some((t) => t.name === "read_note"),
      "native MCP catalog missing",
    );
    const note = await client.callTool({ name: "read_note", arguments: {} });
    check(
      !note.isError && note.content[0].text === "synthetic notebook",
      "native MCP tool result changed",
    );
  } finally {
    if (name === "local-notes") await transport.terminateSession();
    await client.close();
  }
}
const m = await worker.mcp("notes");
const profile = await worker.harnessProfile("fixture");
check(
  profile.profile.codex.model === "fixture-model" &&
    profile.mcp.get("notes").url === m.url,
  "profile resolution changed",
);
check(
  !JSON.stringify({ worker, p, m, profile }).includes(settings.tokens.worker),
  "JSON serialized token",
);
await rejects(() => denied.harnessProfile("fixture"), "forbidden", 403);
await rejects(() => denied.provider("fixture"), "forbidden", 403);
await rejects(() => denied.mcp("notes"), "forbidden", 403);
await rejects(() => denied.subscribe("stolen", "input.v1"), "forbidden", 403);
await rejects(() => worker.publish("private.v1", null), "forbidden", 403);
await rejects(() => denied.mcp("local-notes"), "forbidden", 403);
pass(
  "native MCP SDK with HTTP and stdio upstreams, profiles and independent dependency/subject grants",
);

const [primary, archive] = settings.httpNames;
const beforeHTTP = (await control("/metrics")).httpHits;
const records = await worker.http(primary);
const archivedRecords = await worker.http(archive);
check(
  (await control("/metrics")).httpHits === beforeHTTP,
  "HTTP resolution contacted upstream",
);

const providerOnly = makeNode("provider-only");
await providerOnly.provider(primary);
await rejects(
  () => providerOnly.http(primary),
  "forbidden",
  http.status.forbidden,
);
await rejects(
  () => worker.http("unregistered"),
  "forbidden",
  http.status.forbidden,
);
await rejects(
  () => makeNode("invalid").http(primary),
  "unauthorized",
  http.status.unauthorized,
);
for (const target of [
  archivedRecords.baseURL,
  settings.collectorURL,
  ...http.blockedPaths.map((path) => records.baseURL + path),
]) {
  await rejects(() => records.fetch(target), "invalid_argument");
}
const browser = await records.fetch(records.baseURL, {
  headers: { Origin: "http://browser.invalid" },
});
check(browser.status === http.status.forbidden, "browser access was accepted");
await browser.body?.cancel();
check(
  (await control("/metrics")).httpHits === beforeHTTP,
  "blocked HTTP request contacted upstream",
);

for (const [path, status] of [
  ["cached", http.status.notModified],
  ["redirect", http.status.upstreamRedirect],
]) {
  const response = await records.fetch(new URL(path, records.baseURL));
  check(response.status === status, "native HTTP status changed");
  await response.body?.cancel();
}
check(
  (await control("/metrics")).redirectHits === 0,
  "native HTTP reached a second origin",
);
pass(
  "Go and TypeScript HTTP resolution, independent grants, scope and native statuses",
);

const input = await worker.subscribe("inbox", "input.v1");
const stop = new AbortController();
const attempts = new Map();
const run = input.run(
  async (event, context) => {
    check(
      event.producer === "sender" && event.payload.text === "from Go",
      "Go input changed",
    );
    const service = event.payload.service;
    check(
      settings.httpNames.includes(service),
      "unexpected HTTP service requested",
    );
    const attempt = (attempts.get(event.id) ?? 0) + 1;
    attempts.set(event.id, attempt);
    if (service === primary && attempt === 1)
      throw new Error("synthetic transient failure");

    const { signal } = context;
    const connection = await worker.http(service, { signal });
    const { method, path, query, body } = http.request;
    const response = await connection.fetch(
      new URL(path + "?" + query, connection.baseURL),
      {
        method,
        body,
        signal,
        headers: {
          "Content-Type": "application/json",
          Authorization: "caller",
          "X-Api-Key": "caller",
          Cookie: "caller",
          Cookie2: "caller",
          "Proxy-Authorization": "caller",
        },
      },
    );
    if (
      response.status !== http.status.ok ||
      response.headers.has("set-cookie")
    ) {
      await response.body?.cancel();
      throw new Error("native HTTP record request failed");
    }
    const record = await response.json();
    await context.publish("output.v1", { service, record });
  },
  { signal: stop.signal },
);
try {
  for (const service of settings.httpNames) {
    const seed = await control(
      "/publish?subject=input.v1&service=" + encodeURIComponent(service),
    );
    const result = await control("/result");
    check(
      result.producer === "worker" &&
        result.causationId === seed.id &&
        result.correlationId === seed.id,
      "Go did not receive linked TypeScript output",
    );
    assert.deepEqual(result.payload, { service, record: http.record });
    await until(
      async () =>
        (await control(`/state?id=${seed.id}`)).state === "acknowledged",
    );
    check(
      attempts.get(seed.id) === (service === primary ? 2 : 1),
      "retry/ack mismatch",
    );
  }
} finally {
  stop.abort();
  await run;
}
pass(
  "Go → TypeScript HTTP lookup with two upstream auth configurations → Go delivery, ACK and lineage",
);

await worker.subscribe("offline", "offline.v1");
const offlineID = await sender.publish("offline.v1", { queued: true });
const offline = await worker.subscribe("offline", "offline.v1");
const offlineStop = new AbortController();
const offlineRun = offline.run(
  (event) => {
    check(
      event.id === offlineID && event.payload.queued,
      "offline backlog lost",
    );
  },
  { signal: offlineStop.signal },
);
try {
  await until(
    async () =>
      (await control(`/state?id=${offlineID}`)).state === "acknowledged",
  );
} finally {
  offlineStop.abort();
  await offlineRun;
}

const release = await worker.subscribe("release", "release.v1");
const releaseID = await sender.publish(
  "release.v1",
  "cancel then receive again",
);
const releaseStop = new AbortController();
await release.run(
  (_event, context) => {
    releaseStop.abort();
    check(context.signal.aborted, "handler cancellation not propagated");
  },
  { signal: releaseStop.signal },
);
const replacementStop = new AbortController();
const replacement = release.run(
  (event) => {
    check(event.id === releaseID, "release lost original ID");
  },
  { signal: replacementStop.signal },
);
try {
  await until(
    async () =>
      (await control(`/state?id=${releaseID}`)).state === "acknowledged",
  );
} finally {
  replacementStop.abort();
  await replacement;
}
pass("offline durable inbox and cancellation/release redelivery");

const poison = await worker.subscribe("poison", "poison.v1");
const poisonID = await sender.publish("poison.v1", "bad payload");
const poisonStop = new AbortController();
let failures = 0;
const poisonRun = poison.run(
  () => {
    failures++;
    throw new Error("synthetic parser failure");
  },
  { signal: poisonStop.signal },
);
try {
  await until(
    async () => (await control(`/state?id=${poisonID}`)).state === "failed",
  );
} finally {
  poisonStop.abort();
  await poisonRun;
}
check(failures === 3, "server retry policy changed");
const boundary = await worker.subscribe("boundary", "boundary.v1");
const asciiID = await sender.publish("boundary.v1", "x".repeat(524286));
const htmlID = await sender.publish("boundary.v1", "<".repeat(87381));
const boundaryStop = new AbortController();
const boundaryRun = boundary.run(
  (event) => {
    check(
      event.id === asciiID
        ? event.payload === "x".repeat(524286)
        : event.id === htmlID && event.payload === "<".repeat(87381),
      "encoded boundary payload changed or exceeded delivery response limit",
    );
  },
  { signal: boundaryStop.signal },
);
try {
  for (const id of [asciiID, htmlID])
    await until(
      async () => (await control(`/state?id=${id}`)).state === "acknowledged",
    );
} finally {
  boundaryStop.abort();
  await boundaryRun;
}
await rejects(
  () => sender.publish("boundary.v1", "x".repeat(524287)),
  "invalid_argument",
);
pass("three-failure retention and exact encoded payload boundary");

const aborted = new AbortController();
aborted.abort("private abort reason");
await rejects(() => worker.mcp("notes", { signal: aborted.signal }), "aborted");
await rejects(
  () => worker.http(primary, { signal: aborted.signal }),
  "aborted",
);
for (const [connection, metric] of [
  [p, "streamCanceled"],
  [records, "httpStreamCanceled"],
]) {
  const streamStop = new AbortController();
  const stream = await connection.fetch(connection.baseURL + "stream", {
    signal: streamStop.signal,
  });
  const reader = stream.body.getReader();
  try {
    check(!(await reader.read()).done, "stream was buffered");
  } finally {
    streamStop.abort();
    await reader.cancel().catch(() => {});
    reader.releaseLock();
  }
  await until(async () => (await control("/metrics"))[metric] > 0);
}
const redirectNode = new AlloyNode({
  name: "redirect",
  serverURL: settings.redirectURL,
  clientToken: settings.tokens.worker,
  fetch: globalThis.fetch.bind(globalThis),
});
await rejects(() => redirectNode.provider("fixture"), "transport");
await rejects(() => redirectNode.http(primary), "transport");
check(
  (await control("/metrics")).redirectHits === 0,
  "control redirect received credentials",
);
pass("stream cancellation and no authenticated redirect following");

const revoked = makeNode("revoked");
const cached = await revoked.provider("fixture");
const cachedHTTP = await revoked.http(primary);
const beforeRevoke = (await control("/metrics")).httpHits;
await control("/revoke");
const deniedCached = await cached.fetch(cached.baseURL + "responses");
check(
  deniedCached.status === 401,
  "cached provider settings bypassed revocation",
);
await deniedCached.body.cancel();
const revokedHTTP = await cachedHTTP.fetch(cachedHTTP.baseURL);
check(
  revokedHTTP.status === http.status.unauthorized,
  "cached HTTP settings bypassed revocation",
);
await revokedHTTP.body?.cancel();
await rejects(
  () => revoked.http(primary),
  "unauthorized",
  http.status.unauthorized,
);
check(
  (await control("/metrics")).httpHits === beforeRevoke,
  "revoked HTTP request contacted upstream",
);
await rejects(() => revoked.publish("input.v1", null), "unauthorized", 401);
pass("revocation enforced on previously resolved settings");

console.log(
  JSON.stringify({ runtime, passed: passed.length, liveUpstream: false }),
);
