import { AlloyError, protocol, rejected } from "./errors.js";

/** A trusted Fetch implementation. Runtime/global proxy policy remains caller-owned. */
export type Fetch = typeof globalThis.fetch;
export interface RequestOptions {
  signal?: AbortSignal;
}

export async function readJSON(
  response: Response,
  limit: number,
): Promise<unknown> {
  if (!response.body) protocol();
  const reader = response.body.getReader();
  const chunks: Uint8Array[] = [];
  let size = 0;
  try {
    for (;;) {
      const { done, value } = await reader.read();
      if (done) break;
      size += value.byteLength;
      if (size > limit) protocol();
      chunks.push(value);
    }
    const bytes = new Uint8Array(size);
    let offset = 0;
    for (const chunk of chunks) {
      bytes.set(chunk, offset);
      offset += chunk.byteLength;
    }
    return JSON.parse(
      new TextDecoder("utf-8", { fatal: true }).decode(bytes),
    ) as unknown;
  } catch (error) {
    if (error instanceof AlloyError) throw error;
    return protocol();
  } finally {
    await reader.cancel().catch(() => {});
    reader.releaseLock();
  }
}

export async function discard(response: Response): Promise<void> {
  await response.body?.cancel().catch(() => {});
}

export async function safeFetch(
  fetcher: Fetch,
  request: Request,
): Promise<Response> {
  try {
    if (request.signal.aborted)
      throw new AlloyError("aborted", "Alloy request aborted");
    // Pass policy at dispatch too: Bun 1.4.5 does not reflect Request.credentials
    // from the Request constructor. Never depend on that getter for enforcement.
    const response = await fetcher(request, {
      redirect: "error",
      credentials: "omit",
    });
    if (response.redirected || (response.url && response.url !== request.url)) {
      await discard(response);
      protocol();
    }
    return response;
  } catch (error) {
    if (request.signal.aborted)
      throw new AlloyError("aborted", "Alloy request aborted");
    if (error instanceof AlloyError) throw error;
    throw new AlloyError("transport", "Alloy request failed");
  }
}

export class Transport {
  #token: string;
  #fetch: Fetch;
  readonly baseURL: string;
  readonly name: string;

  constructor(baseURL: string, name: string, token: string, fetcher: Fetch) {
    this.baseURL = baseURL;
    this.name = name;
    this.#token = token;
    this.#fetch = fetcher;
  }

  get token(): string {
    return this.#token;
  }
  get fetcher(): Fetch {
    return this.#fetch;
  }

  async request<T>(
    path: string,
    body: string | undefined,
    status: number | readonly number[],
    consume: (response: Response) => Promise<T>,
    options: RequestOptions = {},
    timeout = 5_000,
  ): Promise<T> {
    const deadline = new AbortController();
    const timer = setTimeout(() => deadline.abort(), timeout);
    const signal = options.signal
      ? AbortSignal.any([options.signal, deadline.signal])
      : deadline.signal;
    try {
      const headers = new Headers({ Authorization: `Bearer ${this.#token}` });
      if (body !== undefined) {
        headers.set("Content-Type", "application/json");
        headers.set("X-Alloy-Node", this.name);
      }
      const response = await safeFetch(
        this.#fetch,
        new Request(this.baseURL + path, {
          method: body === undefined ? "GET" : "POST",
          headers,
          ...(body === undefined ? {} : { body }),
          signal,
          redirect: "error",
          credentials: "omit",
        }),
      );
      if (
        Array.isArray(status)
          ? !status.includes(response.status)
          : response.status !== status
      ) {
        await discard(response);
        throw rejected(response.status);
      }
      return await consume(response);
    } catch (error) {
      if (options.signal?.aborted)
        throw new AlloyError("aborted", "Alloy request aborted");
      if (deadline.signal.aborted)
        throw new AlloyError("timeout", "Alloy request timed out");
      if (error instanceof AlloyError) throw error;
      throw new AlloyError("transport", "Alloy request failed");
    } finally {
      clearTimeout(timer);
    }
  }

  toJSON() {
    return { type: "AlloyTransport", credentials: "[redacted]" };
  }
}
