import assert from "node:assert/strict";
import test from "node:test";
import { runRelay } from "./relay.mjs";

test("relay registers before seeding and uses explicit delivery context for followups", async () => {
  const events = [];
  const stop = new AbortController();
  const n = {
    async subscribe(name, subject) {
      events.push(["subscribe", name, subject]);
      return {
        async run(handler) {
          await handler(
            { payload: "hello from OpenCode" },
            {
              signal: stop.signal,
              async publish(subject, payload) {
                events.push(["context.publish", subject, payload]);
                return "reply";
              },
            },
          );
        },
      };
    },
    async publish(subject, payload) {
      events.push(["publish", subject, payload]);
      return "seed";
    },
  };
  await runRelay(n, async () => "fixture reply", {
    signal: stop.signal,
    start: true,
    paceMilliseconds: 0,
    log() {},
  });
  assert.deepEqual(
    events.map(([action]) => action),
    ["subscribe", "publish", "context.publish"],
  );
  assert.equal(events[2][1], "alpha.harness.codex.message.v1");
});

test("invalid incoming payload does not run the native harness", async () => {
  let turns = 0;
  const n = {
    async subscribe() {
      return {
        async run(handler) {
          await handler({ payload: {} }, {});
        },
      };
    },
  };
  await assert.rejects(
    runRelay(
      n,
      async () => {
        turns++;
        return "reply";
      },
      { log() {} },
    ),
  );
  assert.equal(turns, 0);
});
