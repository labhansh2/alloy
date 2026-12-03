import assert from "node:assert/strict";
import { readFile } from "node:fs/promises";
import test from "node:test";
import { AlloyNode } from "../dist/index.js";
import { parseDelivery } from "../dist/events.js";

const fixture = JSON.parse(
  await readFile(new URL("../../protocol/v1.json", import.meta.url), "utf8"),
);
const config = {
  name: "worker",
  serverURL: "http://127.0.0.1:32123",
  clientToken: "a".repeat(64),
};
const expired = () => new Date(Date.now() + 300_000).toISOString();
const delivery = () => ({
  ...fixture.examples.leasedEvent,
  expiresAt: expired(),
});

test("Go event fixture decodes with its field names and lineage", () => {
  const d = parseDelivery(fixture.examples.leasedEvent, "input.v1");
  assert.deepEqual(d.event, fixture.examples.leasedEvent.event);
  assert.equal(d.expiresAt, Date.parse("2026-12-03T12:05:00Z"));
  for (const value of [
    {},
    { ...delivery(), lease: "bad/lease" },
    { ...delivery(), event: { ...delivery().event, subject: "other.v1" } },
    { ...delivery(), event: { ...delivery().event, correlationId: "" } },
    { ...delivery(), expiresAt: "yesterday" },
  ]) {
    assert.throws(() => parseDelivery(value, "input.v1"), { code: "protocol" });
  }
});

test("publishing validates encoded UTF-8 limit and serializes payload only once", async () => {
  const bodies = [];
  const n = new AlloyNode({
    ...config,
    fetch: async (request) => {
      assert.equal(request.headers.get("X-Alloy-Node"), "worker");
      bodies.push(await request.text());
      return Response.json(fixture.examples.published, { status: 201 });
    },
  });
  assert.equal(
    await n.publish("input.v1", "x".repeat(524286)),
    "accepted-event",
  );
  await assert.rejects(n.publish("input.v1", "x".repeat(524287)), {
    code: "invalid_argument",
  });
  await assert.rejects(n.publish("input.v1", "é".repeat(262144)), {
    code: "invalid_argument",
  });
  for (const value of [
    undefined,
    { x: undefined },
    NaN,
    Infinity,
    1n,
    () => {},
    Symbol("x"),
  ]) {
    await assert.rejects(n.publish("input.v1", value), {
      code: "invalid_argument",
    });
  }
  const circular = {};
  circular.self = circular;
  await assert.rejects(n.publish("input.v1", circular), {
    code: "invalid_argument",
  });
  for (const subject of ["a..b", ".a", "a.", "a/b", "", "a".repeat(129)]) {
    await assert.rejects(n.publish(subject, null), {
      code: "invalid_argument",
    });
  }
  let serializations = 0;
  await n.publish("input.v1", {
    toJSON() {
      serializations++;
      return "payload";
    },
  });
  assert.equal(serializations, 1);
  assert.equal(JSON.parse(bodies[1]).payload, "payload");
  assert.equal(bodies.length, 2);
});

test("serial handler ACK and context publishing preserve Go lineage", async () => {
  const stop = new AbortController();
  const bodies = [];
  let claims = 0;
  const n = new AlloyNode({
    ...config,
    fetch: async (request) => {
      const path = new URL(request.url).pathname;
      const body = JSON.parse(await request.text());
      bodies.push({ path, body });
      if (path.endsWith("/claim")) {
        if (++claims === 1) return Response.json(delivery());
        stop.abort();
      }
      if (path === "/v1/events")
        return Response.json({ id: "followup" }, { status: 201 });
      return new Response(null, { status: 204 });
    },
  });
  const sub = await n.subscribe("inbox", "input.v1");
  await sub.run(
    async (event, context) => {
      assert.equal(event.id, "accepted-event");
      await context.publish("output.v1", { reply: "hello" });
    },
    { signal: stop.signal },
  );
  const published = bodies.find(({ path }) => path === "/v1/events").body;
  assert.equal(published.correlationId, "root-event");
  assert.equal(published.causationId, "accepted-event");
  assert.equal(
    bodies.find(({ path }) => path.endsWith("/finish")).body.outcome,
    "ack",
  );
});

test("handler errors are failed without exposing private exception contents", async () => {
  const stop = new AbortController();
  let finish;
  let claims = 0;
  const n = new AlloyNode({
    ...config,
    fetch: async (request) => {
      if (request.url.endsWith("/claim") && ++claims === 1)
        return Response.json(delivery());
      if (request.url.endsWith("/finish")) {
        finish = await request.json();
      }
      if (claims > 1) stop.abort();
      return new Response(null, { status: 204 });
    },
  });
  const sub = await n.subscribe("inbox", "input.v1");
  await sub.run(
    () => {
      throw new Error("private payload and credential");
    },
    { signal: stop.signal },
  );
  assert.equal(finish.outcome, "fail");
  assert.ok(!JSON.stringify(finish).includes("private"));
});

test("cancellation releases with an independent cleanup signal; concurrent run rejected", async () => {
  const stop = new AbortController();
  let finish;
  let sub;
  const n = new AlloyNode({
    ...config,
    fetch: async (request) => {
      if (request.url.endsWith("/claim")) return Response.json(delivery());
      if (request.url.endsWith("/finish")) {
        assert.equal(request.signal.aborted, false);
        finish = await request.json();
      }
      return new Response(null, { status: 204 });
    },
  });
  sub = await n.subscribe("inbox", "input.v1");
  await sub.run(
    async (_event, context) => {
      await assert.rejects(
        sub.run(() => {}),
        { code: "invalid_argument" },
      );
      stop.abort();
      assert.equal(context.signal.aborted, true);
    },
    { signal: stop.signal },
  );
  assert.equal(finish.outcome, "release");
  await sub.run(() => {}, { signal: stop.signal });
});

test("handler lease deadline, stale finish and expired deliveries are handled safely", async () => {
  for (const stale of [false, true]) {
    const stop = new AbortController();
    let claims = 0;
    let finish;
    let handlerRan = false;
    const n = new AlloyNode({
      ...config,
      fetch: async (request) => {
        if (request.url.endsWith("/claim")) {
          if (++claims === 1)
            return Response.json({
              ...delivery(),
              expiresAt: new Date(
                Date.now() + (stale ? -10 : 2050),
              ).toISOString(),
            });
          stop.abort();
        }
        if (request.url.endsWith("/finish")) {
          finish = await request.json();
          return new Response(null, { status: 409 });
        }
        return new Response(null, { status: 204 });
      },
    });
    const sub = await n.subscribe("inbox", "input.v1");
    await sub.run(
      async (_event, { signal }) => {
        handlerRan = true;
        await new Promise((resolve) =>
          signal.addEventListener("abort", resolve, { once: true }),
        );
      },
      { signal: stop.signal },
    );
    assert.equal(handlerRan, !stale);
    assert.equal(finish?.outcome, stale ? undefined : "fail");
    assert.equal(claims, 2);
  }
});
