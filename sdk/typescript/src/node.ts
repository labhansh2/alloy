import { invalid } from "./errors.js";
import { EventClient, type JSONValue, type Subscription } from "./events.js";
import {
  httpConnection,
  type HTTPConnection,
  ProviderConnection,
  MCPConnection,
} from "./connections.js";
import { parseProfile, type HarnessConnection } from "./profiles.js";
import {
  publicEndpoint,
  resourceName,
  serverURL,
  validName,
  wire,
} from "./protocol.js";
import {
  discard,
  readJSON,
  Transport,
  type Fetch,
  type RequestOptions,
} from "./transport.js";

export interface NodeConfig {
  name: string;
  serverURL: string;
  clientToken: string;
  /** Required trusted transport: its runtime/global proxy policy is caller-owned. */
  fetch: Fetch;
}

/** An HTTP node consumer; construction performs no I/O and starts no session/process. */
export class AlloyNode {
  #transport: Transport;
  #events: EventClient;

  constructor(config: NodeConfig) {
    if (!validName(config.name)) invalid("Invalid Alloy node name");
    if (
      typeof config.clientToken !== "string" ||
      config.clientToken.length < 32 ||
      config.clientToken.length > 4096 ||
      /[^\x21-\x7e]/.test(config.clientToken)
    )
      invalid(
        "Alloy token requires 32–4096 printable non-whitespace ASCII characters",
      );
    if (typeof config.serverURL !== "string")
      invalid("Invalid Alloy server URL");
    if (typeof config.fetch !== "function")
      invalid("An explicit trusted fetch transport is required");
    const url = serverURL(config.serverURL);
    this.#transport = new Transport(
      url,
      config.name,
      config.clientToken,
      config.fetch,
    );
    this.#events = new EventClient(this.#transport);
  }

  publish(
    subject: string,
    payload: JSONValue,
    options?: RequestOptions,
  ): Promise<string> {
    return this.#events.publish(subject, payload, options);
  }

  subscribe<T = JSONValue>(
    name: string,
    subject: string,
    options?: RequestOptions,
  ): Promise<Subscription<T>> {
    return this.#events.subscribe<T>(name, subject, options);
  }

  async http(name: string, options?: RequestOptions): Promise<HTTPConnection> {
    resourceName(name);
    const path = wire.httpPrefix + name;
    await this.#transport.request(path, undefined, 204, discard, options);
    return httpConnection(
      this.#transport.baseURL + path + "/http/",
      this.#transport.token,
      this.#transport.fetcher,
    );
  }

  async provider(
    name: string,
    options?: RequestOptions,
  ): Promise<ProviderConnection> {
    resourceName(name);
    await this.#transport.request(
      wire.providerPrefix + name,
      undefined,
      204,
      discard,
      options,
    );
    return this.#provider(name);
  }

  async mcp(name: string, options?: RequestOptions): Promise<MCPConnection> {
    resourceName(name);
    await this.#transport.request(
      wire.mcpPrefix + name,
      undefined,
      204,
      discard,
      options,
    );
    return this.#mcp(name);
  }

  async publicMCP(
    name: string,
    options?: RequestOptions,
  ): Promise<MCPConnection> {
    resourceName(name);
    const endpoint = await this.#transport.request(
      wire.mcpPrefix + name + "?public=true",
      undefined,
      204,
      async (response) => {
        const endpoint = publicEndpoint(
          response.headers.get(wire.publicEndpointHeader),
        );
        await discard(response);
        return endpoint;
      },
      options,
    );
    return new MCPConnection(
      endpoint,
      this.#transport.token,
      this.#transport.fetcher,
    );
  }

  async harnessProfile(
    name: string,
    options?: RequestOptions,
  ): Promise<HarnessConnection> {
    resourceName(name);
    const profile = await this.#transport.request(
      wire.profilePrefix + name,
      undefined,
      200,
      async (response) =>
        parseProfile(await readJSON(response, wire.maxProfileBytes)),
      options,
    );
    return Object.freeze({
      profile,
      provider: this.#provider(profile.provider),
      mcp: new Map(profile.mcp.map((name) => [name, this.#mcp(name)])),
    });
  }

  #provider(name: string): ProviderConnection {
    return new ProviderConnection(
      this.#transport.baseURL + wire.providerPrefix + name + "/http/",
      this.#transport.token,
      this.#transport.fetcher,
    );
  }

  #mcp(name: string): MCPConnection {
    return new MCPConnection(
      this.#transport.baseURL + wire.mcpPrefix + name + "/http",
      this.#transport.token,
      this.#transport.fetcher,
    );
  }

  toJSON() {
    return { type: "AlloyNode", credentials: "[redacted]" };
  }
  toString() {
    return "AlloyNode{credentials:[redacted]}";
  }
}
