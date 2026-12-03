// Isolated, disposable credential probe: proxy routing is owned by runtime fetch.
import { AlloyNode } from "../dist/index.js";

const env = (key) => (globalThis.Deno ? Deno.env.get(key) : process.env[key]);
const settings = JSON.parse(env("ALLOY_TEST_SETTINGS"));
try {
  await new AlloyNode({
    name: "proxy-probe",
    serverURL: settings.serverURL,
    clientToken: settings.tokens.worker,
    fetch: globalThis.fetch.bind(globalThis),
  }).provider("fixture");
  console.log("proxy-probe: access succeeded");
} catch {
  console.log("proxy-probe: access rejected");
}
