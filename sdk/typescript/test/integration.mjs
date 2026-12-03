// Node-only test orchestration. The SDK and conformance consumer are runtime-neutral.
import { spawn, spawnSync } from "node:child_process";
import { mkdtemp, rm } from "node:fs/promises";
import { tmpdir } from "node:os";
import { join } from "node:path";
import { createInterface } from "node:readline";
import { once } from "node:events";

const runtimes = (process.env.ALLOY_SDK_RUNTIMES ?? "node,bun,deno").split(",");
for (const runtime of runtimes) {
  if (
    !["node", "bun", "deno"].includes(runtime) ||
    spawnSync(runtime, ["--version"], { stdio: "ignore" }).status !== 0
  ) {
    throw new Error(
      `Runtime unavailable: ${runtime}. Install it or explicitly set ALLOY_SDK_RUNTIMES=node for a partial run.`,
    );
  }
}
const dir = await mkdtemp(join(tmpdir(), "alloy-ts-integration-"));
const binary = join(
  dir,
  process.platform === "win32" ? "fixture.exe" : "fixture",
);
try {
  const build = spawnSync(
    "go",
    ["build", "-o", binary, "./sdk/typescript/test/fixture"],
    { stdio: "inherit" },
  );
  if (build.status !== 0) throw new Error("Go fixture build failed");
  for (const runtime of runtimes) {
    const fixture = spawn(binary, [], { stdio: ["ignore", "pipe", "inherit"] });
    const exited = once(fixture, "exit");
    const lines = createInterface({ input: fixture.stdout });
    try {
      const settings = await Promise.race([
        once(lines, "line").then(([line]) => JSON.parse(line)),
        exited.then(() => {
          throw new Error("Go fixture exited before readiness");
        }),
      ]);
      // No production keys, login or outbound provider requests. Settings stay in
      // the child's environment, never arguments or console output.
      const args =
        runtime === "deno"
          ? [
              "run",
              "--allow-env",
              "--allow-net",
              "--allow-read",
              "--node-modules-dir=manual",
            ]
          : [];
      args.push("sdk/typescript/test/conformance.mjs");
      const child = spawn(runtime, args, {
        stdio: "inherit",
        env: { ...process.env, ALLOY_TEST_SETTINGS: JSON.stringify(settings) },
      });
      const timer = setTimeout(() => child.kill("SIGKILL"), 45_000);
      let code;
      try {
        [code] = await once(child, "exit");
      } finally {
        clearTimeout(timer);
      }
      if (code !== 0) throw new Error(`${runtime} conformance failed`);
      const probeArgs =
        runtime === "deno"
          ? [
              "run",
              "--allow-env",
              "--allow-net",
              "--allow-read",
              "--node-modules-dir=manual",
            ]
          : [];
      const proxyEnv = {
        ...process.env,
        ALLOY_TEST_SETTINGS: JSON.stringify(settings),
      };
      for (const key of [
        "HTTP_PROXY",
        "HTTPS_PROXY",
        "ALL_PROXY",
        "http_proxy",
        "https_proxy",
        "all_proxy",
      ])
        proxyEnv[key] = settings.proxyURL;
      proxyEnv.NO_PROXY = "";
      proxyEnv.no_proxy = "";
      const probe = spawnSync(
        runtime,
        [...probeArgs, "sdk/typescript/test/proxy-probe.mjs"],
        { env: proxyEnv, stdio: "inherit", timeout: 15_000 },
      );
      if (probe.status !== 0) throw new Error(`${runtime} proxy probe failed`);
      const metrics = await fetch(settings.controlURL + "/metrics", {
        headers: { Authorization: `Bearer ${settings.tokens.control}` },
        signal: AbortSignal.timeout(5000),
      }).then((r) => r.json());
      console.log(
        JSON.stringify({
          runtime,
          environmentProxyRequests: metrics.proxyHits,
          environmentProxySawFixtureToken: metrics.proxyCredentials > 0,
          note: "runtime fetch owns proxy policy; disposable fixture credentials only",
        }),
      );
    } finally {
      lines.close();
      fixture.kill("SIGTERM");
      const timer = setTimeout(() => fixture.kill("SIGKILL"), 5000);
      try {
        await exited;
      } finally {
        clearTimeout(timer);
      }
    }
  }
} finally {
  await rm(dir, { recursive: true, force: true });
}
