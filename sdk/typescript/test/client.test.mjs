import assert from "node:assert/strict";
import { readFile } from "node:fs/promises";
import test from "node:test";
import { AlloyNode, AlloyError } from "../dist/index.js";
import { wire } from "../dist/protocol.js";
import { Transport, readJSON } from "../dist/transport.js";

const token = "a".repeat(64);
const base = "http://127.0.0.1:32123";
const config = { name: "worker", serverURL: base, clientToken: token };
const fixture = JSON.parse(
  await readFile(new URL("../../protocol/v1.json", import.meta.url), "utf8"),
);

test("control deadlines include response streaming and sanitize abort/transport causes", async () => {
  const transport = new Transport(base, "worker", token, async (request) => {
    return new Response(
      new ReadableStream({
        start(controller) {
          request.signal.addEventListener(
            "abort",
            () => controller.error(new Error(token)),
            { once: true },
          );
          controller.enqueue(new TextEncoder().encode('{"incomplete":'));
        },
      }),
    );
  });
  await assert.rejects(
    transport.request(
      "/test",
      undefined,
      200,
      (r) => readJSON(r, 1024),
      {},
      10,
    ),
    (error) =>
      error.code === "timeout" &&
      error.cause === undefined &&
      !String(error).includes(token),
  );
});

test("wire routes and limits match the Go-checked shared snapshot", () => {
  assert.deepEqual(wire, { ...fixture.routes, ...fixture.limits });
});

test("HTTP resolution uses the Go-checked access and gateway paths", async () => {
  const { name, accessPath, basePath } = fixture.examples.http;
  const calls = [];
  const node = new AlloyNode({
    ...config,
    fetch: async (request) => {
      calls.push(request);
      return new Response(null, { status: 204 });
    },
  });
  for (const badName of [
    "",
    ".",
    "..",
    "bad/name",
    "bad%20name",
    "a".repeat(129),
  ])
    await assert.rejects(node.http(badName), { code: "invalid_argument" });
  assert.equal(calls.length, 0);

  const connection = await node.http(name);
  assert.equal(connection.baseURL, base + basePath);
  assert.equal(calls.length, 1);
  assert.equal(calls[0].method, "GET");
  assert.equal(calls[0].url, base + accessPath);
  assert.equal(calls[0].headers.get("Authorization"), `Bearer ${token}`);
  assert.equal(calls[0].body, null);
  assert.equal(connection.token, undefined);
  assert.ok(!JSON.stringify(connection).includes(token));
  assert.ok(!String(connection.fetch).includes(token));
});

test("HTTP resolution rejects unexpected control statuses and cancels their bodies", async () => {
  for (const status of [200, 302, 401, 403, 500]) {
    let canceled = false;
    const node = new AlloyNode({
      ...config,
      fetch: async () =>
        new Response(
          new ReadableStream({
            start(controller) {
              controller.enqueue(new TextEncoder().encode(token));
            },
            cancel() {
              canceled = true;
            },
          }),
          { status },
        ),
    });
    await assert.rejects(
      node.http("records"),
      (error) =>
        error instanceof AlloyError &&
        error.status === status &&
        error.code ===
          ({ 401: "unauthorized", 403: "forbidden" }[status] ?? "http") &&
        !String(error).includes(token),
    );
    assert.ok(canceled);
  }
});

test("HTTP fetch dispatches only within its gateway and cancels redirect bodies", async () => {
  let request;
  let policy;
  let canceled = false;
  const node = new AlloyNode({
    ...config,
    fetch: async (input, init) => {
      if (!input.url.endsWith("/http/redirect"))
        return new Response(null, { status: 204 });
      request = input;
      policy = init;
      return new Response(
        new ReadableStream({
          cancel() {
            canceled = true;
          },
        }),
        { status: 307, headers: { Location: "https://example.com/" } },
      );
    },
  });
  const connection = await node.http("records");
  const abort = new AbortController();
  abort.abort(token);
  await assert.rejects(
    connection.fetch(connection.baseURL, { signal: abort.signal }),
    {
      code: "aborted",
    },
  );
  const native = new Request(connection.baseURL + "redirect", {
    redirect: "follow",
    credentials: "include",
    headers: {
      Authorization: "caller",
      Cookie: "caller",
      Cookie2: "caller",
      "Proxy-Authorization": "caller",
      Host: "example.com",
    },
  });
  await assert.rejects(connection.fetch(native), { code: "invalid_argument" });
  assert.ok(canceled);
  assert.equal(request.headers.get("Authorization"), `Bearer ${token}`);
  for (const name of ["Cookie", "Cookie2", "Proxy-Authorization", "Host"])
    assert.equal(request.headers.get(name), null);
  assert.equal(native.headers.get("Authorization"), "caller");
  assert.deepEqual(policy, { redirect: "error", credentials: "omit" });
});

test("construction is inert and rejects normalized/remote URLs", () => {
  assert.throws(() => new AlloyNode(config), { code: "invalid_argument" });
  let calls = 0;
  const fetch = async () => {
    calls++;
    throw new Error("unexpected I/O");
  };
  for (const serverURL of [
    base,
    "https://example.org",
    "https://127.0.0.1:1234/",
    "http://127.2.3.4:80/",
    "http://[::1]:1234",
    "http://[::ffff:127.0.0.1]:1234",
    "http://host.docker.internal:1234",
  ]) {
    new AlloyNode({ ...config, serverURL, fetch });
  }
  for (const serverURL of [
    "http://localhost:1234",
    "https://example.org:0",
    "https://example.org:",
    "https://example.org:65536",
    "https://example.org/./",
    "https://u@example.org",
    "https://example.org?",
    "https://example.org#",
    "https://example.org\\foo",
    "http://127.0.0.1",
    "http://127.1:1234",
    "http://2130706433:1234",
    "http://0177.0.0.1:1234",
    "http://127.0.0.1:0",
    "http://127.0.0.1:65536",
    "http://127.0.0.1:1234/./",
    "http://127.0.0.1:1234?",
    "http://127.0.0.1:1234#",
    "http://user@127.0.0.1:1234",
    "http://192.0.2.1:1234",
    "http://127.0.0.1:1234\n",
  ]) {
    assert.throws(
      () => new AlloyNode({ ...config, serverURL, fetch }),
      AlloyError,
      serverURL,
    );
  }
  for (const clientToken of [
    "",
    "short",
    "a".repeat(4097),
    token + "\n",
    token + "é",
  ]) {
    assert.throws(
      () => new AlloyNode({ ...config, clientToken, fetch }),
      AlloyError,
    );
  }
  assert.equal(calls, 0);
});

test("native fetch is authenticated, endpoint-bound, redirect-free and redacted", async () => {
  const calls = [];
  const policies = [];
  const n = new AlloyNode({
    ...config,
    fetch: async (request, init) => {
      calls.push(request);
      policies.push(init);
      return new Response(null, {
        status:
          request.url.endsWith("/http") || request.url.includes("/http/")
            ? 200
            : 204,
      });
    },
  });
  const provider = await n.provider("fixture");
  const mcp = await n.mcp("notes");
  await provider.fetch(provider.baseURL + "responses", {
    method: "POST",
    body: "{}",
    redirect: "follow",
    credentials: "include",
    headers: { Cookie: "ambient", Authorization: "other" },
  });
  await mcp.fetch(mcp.url, { method: "POST", body: "{}" });
  for (const request of calls) {
    assert.equal(request.headers.get("Authorization"), `Bearer ${token}`);
    assert.equal(request.headers.get("Cookie"), null);
    assert.equal(request.redirect, "error");
  }
  for (const policy of policies)
    assert.deepEqual(policy, { redirect: "error", credentials: "omit" });
  for (const url of [
    "https://example.com/",
    base + "/v1/events",
    provider.baseURL + "../other",
    provider.baseURL + "%2fescape",
  ]) {
    await assert.rejects(provider.fetch(url), AlloyError);
  }
  for (const url of [mcp.url + "?x=1", mcp.url + "/", "https://example.com/"])
    await assert.rejects(mcp.fetch(url), AlloyError);
  assert.equal(calls.length, 4);
  assert.equal(provider.token, token);
  assert.equal(mcp.token, token);
  assert.ok(!JSON.stringify({ n, provider, mcp }).includes(token));
  assert.ok(!String(provider).includes(token));
});

test("resource validation happens before I/O; HTTP and transport failures are sanitized", async () => {
  let calls = 0;
  const n = new AlloyNode({
    ...config,
    fetch: async () => {
      calls++;
      return new Response(token, { status: 403 });
    },
  });
  for (const name of [".", "..", "bad/name", "", "x".repeat(129)])
    await assert.rejects(n.provider(name), { code: "invalid_argument" });
  assert.equal(calls, 0);
  await assert.rejects(
    n.provider("fixture"),
    (e) =>
      e.code === "forbidden" && e.status === 403 && !String(e).includes(token),
  );
  const broken = new AlloyNode({
    ...config,
    fetch: async () => {
      throw new Error(token);
    },
  });
  await assert.rejects(
    broken.mcp("notes"),
    (e) =>
      e.code === "transport" &&
      !String(e).includes(token) &&
      e.cause === undefined,
  );
  const abort = new AbortController();
  abort.abort(token);
  await assert.rejects(n.mcp("notes", { signal: abort.signal }), {
    code: "aborted",
  });
  assert.equal(calls, 1);
});

test("profile resolution validates structure, dependencies and body bound", async () => {
  const create = (value) =>
    new AlloyNode({ ...config, fetch: async () => Response.json(value) });
  const resolved = await create(fixture.examples.profile).harnessProfile(
    "notes",
  );
  assert.equal(
    resolved.provider.baseURL,
    base + "/alloy/providers/fixture/http/",
  );
  assert.equal(resolved.mcp.get("notes").url, base + "/v1/mcp/notes/http");
  assert.deepEqual(resolved.profile, fixture.examples.profile);
  assert.ok(!JSON.stringify(resolved).includes(token));
  for (const value of [
    {},
    { provider: "fixture", codex: {}, opencode: {} },
    { provider: "fixture", codex: {}, mcp: ["notes", "notes"] },
    { provider: "fixture", codex: {}, mcp: ["notes.account"] },
    { provider: "fixture", opencode: { model: "x", api: "unsupported" } },
    { provider: "fixture", codex: { model: 3 } },
    { ...fixture.examples.profile, extra: "x".repeat(65536) },
  ]) {
    await assert.rejects(create(value).harnessProfile("notes"), {
      code: "protocol",
    });
  }
});

test("public MCP only accepts a validated HTTPS endpoint", async () => {
  for (const endpoint of [
    "http://example.com/mcp",
    "https://u:p@example.com/mcp",
    "https://example.com/mcp?",
    "https://example.com/mcp#",
    "",
  ]) {
    const n = new AlloyNode({
      ...config,
      fetch: async () =>
        new Response(null, {
          status: 204,
          headers: { "Alloy-MCP-Endpoint": endpoint },
        }),
    });
    await assert.rejects(n.publicMCP("notes"), { code: "protocol" });
  }
  const n = new AlloyNode({
    ...config,
    fetch: async () =>
      new Response(null, {
        status: 204,
        headers: { "Alloy-MCP-Endpoint": "https://example.com/mcp" },
      }),
  });
  assert.equal((await n.publicMCP("notes")).url, "https://example.com/mcp");
});

test("remote MCP keeps the configured HTTPS origin and bearer", async () => {
  const serverURL = "https://alloy.example.org:8443";
  const n = new AlloyNode({
    ...config,
    serverURL,
    fetch: async (request) => {
      assert.equal(request.url, serverURL + "/v1/mcp/notes");
      assert.equal(request.headers.get("authorization"), "Bearer " + token);
      assert.equal(request.redirect, "error");
      return new Response(null, { status: 204 });
    },
  });
  assert.equal((await n.mcp("notes")).url, serverURL + "/v1/mcp/notes/http");
});
