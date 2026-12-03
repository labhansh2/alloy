import assert from "node:assert/strict";
import test from "node:test";
import { readFile } from "node:fs/promises";
import { AlloyNode } from "../dist/index.js";

const fixture = JSON.parse(
  await readFile(new URL("../../protocol/v1.json", import.meta.url), "utf8"),
);

test("event limits account for Go HTML and Unicode separator escaping", async () => {
  const bodies = [];
  const n = new AlloyNode({
    name: "worker",
    serverURL: "http://127.0.0.1:1234",
    clientToken: "a".repeat(64),
    fetch: async (request) => {
      bodies.push(await request.text());
      return Response.json({ id: "accepted" }, { status: 201 });
    },
  });
  await n.publish("input.v1", "<>&\u2028\u2029");
  assert.ok(bodies[0].includes('"payload":' + fixture.examples.encodedPayload));
  assert.equal(JSON.parse(bodies[0]).payload, "<>&\u2028\u2029");
  await n.publish("input.v1", "<".repeat(87381));
  const encoded = bodies[1].slice(bodies[1].indexOf('"payload":') + 10, -1);
  assert.equal(new TextEncoder().encode(encoded).byteLength, 524288);
  await assert.rejects(n.publish("input.v1", "<".repeat(87382)), {
    code: "invalid_argument",
  });
  assert.equal(bodies.length, 2);
});
