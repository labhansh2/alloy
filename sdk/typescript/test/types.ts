import OpenAI from "openai";
import { Client } from "@modelcontextprotocol/sdk/client/index.js";
import { StreamableHTTPClientTransport } from "@modelcontextprotocol/sdk/client/streamableHttp.js";
import {
  AlloyNode,
  type HTTPConnection,
  type JSONValue,
} from "../dist/index.js";

// Declaration-only consumer checks; this file is typechecked, never executed.
export async function nativeClients(node: AlloyNode, signal: AbortSignal) {
  const records: HTTPConnection = await node.http("records", { signal });
  const response: Response = await records.fetch(
    new URL("records/42", records.baseURL),
    { signal },
  );
  await response.json();
  // @ts-expect-error HTTP does not expose a raw token.
  records.token;

  const p = await node.provider("fixture", { signal });
  const openai = new OpenAI({
    baseURL: p.baseURL,
    apiKey: p.token,
    fetch: p.fetch,
    maxRetries: 0,
  });
  await openai.responses.create(
    { model: "fixture", input: "test" },
    { signal },
  );
  const m = await node.mcp("notes", { signal });
  const client = new Client({ name: "types", version: "1" });
  await client.connect(
    new StreamableHTTPClientTransport(new URL(m.url), { fetch: m.fetch }),
  );
  await client.close();
  const sub = await node.subscribe<{ text: string }>("inbox", "input.v1");
  await sub.run(
    async (event, context) => {
      const text: string = event.payload.text;
      await context.publish("output.v1", { text });
    },
    { signal },
  );
  // @ts-expect-error JSON payloads cannot contain bigint.
  await node.publish("input.v1", 1n);
  // @ts-expect-error transport selection must be explicit.
  new AlloyNode({
    name: "test",
    serverURL: "http://127.0.0.1:1234",
    clientToken: "a".repeat(32),
  });
}

export const payload: JSONValue = { array: [null, true, 1, "text"] };
