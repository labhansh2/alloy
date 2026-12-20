import { invalid } from "./errors.js";
import { discard, safeFetch, type Fetch } from "./transport.js";

/** Native HTTP settings; the authenticated fetch retains the client's Alloy grants. */
export interface HTTPConnection {
  readonly baseURL: string;
  readonly fetch: Fetch;
}

export function httpConnection(
  baseURL: string,
  token: string,
  fetcher: Fetch,
): HTTPConnection {
  return Object.freeze({
    baseURL,
    fetch: authenticatedFetch(baseURL, token, fetcher, false),
  });
}

/** Settings for a native HTTP SDK. Token retains ALL of this client's Alloy grants. */
export class ProviderConnection {
  #token: string;
  readonly baseURL: string;
  readonly fetch: Fetch;

  constructor(baseURL: string, token: string, fetcher: Fetch) {
    this.baseURL = baseURL;
    this.#token = token;
    this.fetch = authenticatedFetch(baseURL, token, fetcher, false);
  }

  get token(): string {
    return this.#token;
  }
  toJSON() {
    return {
      type: "ProviderConnection",
      baseURL: this.baseURL,
      credentials: "[redacted]",
    };
  }
  toString() {
    return "ProviderConnection{credentials:[redacted]}";
  }
}

/** Native Streamable HTTP endpoint, not an Alloy tool invocation wrapper. */
export class MCPConnection {
  #token: string;
  readonly url: string;
  readonly fetch: Fetch;

  constructor(url: string, token: string, fetcher: Fetch) {
    this.url = url;
    this.#token = token;
    this.fetch = authenticatedFetch(url, token, fetcher, true);
  }

  get token(): string {
    return this.#token;
  }
  toJSON() {
    return { type: "MCPConnection", url: this.url, credentials: "[redacted]" };
  }
  toString() {
    return "MCPConnection{credentials:[redacted]}";
  }
}

function authenticatedFetch(
  endpoint: string,
  token: string,
  fetcher: Fetch,
  exact: boolean,
): Fetch {
  const allowed = new URL(endpoint);
  return async (input, init) => {
    let request: Request;
    try {
      request = new Request(input, {
        ...init,
        redirect: "error",
        credentials: "omit",
      });
    } catch {
      return invalid("Invalid native request");
    }
    const url = new URL(request.url);
    if (
      url.username ||
      url.password ||
      url.hash ||
      (exact
        ? url.href !== allowed.href
        : url.origin !== allowed.origin ||
          !url.pathname.startsWith(allowed.pathname) ||
          /[%\\]/.test(url.pathname))
    )
      invalid("Native client may only contact its configured Alloy gateway");
    const headers = new Headers(request.headers);
    headers.set("Authorization", `Bearer ${token}`);
    headers.delete("Cookie");
    headers.delete("Cookie2");
    headers.delete("Proxy-Authorization");
    headers.delete("Host");
    const response = await safeFetch(
      fetcher,
      new Request(request, { headers }),
    );
    if (
      response.status >= 300 &&
      response.status < 400 &&
      response.status !== 304
    ) {
      await discard(response);
      invalid("Native gateway redirects are not supported");
    }
    return response;
  };
}
