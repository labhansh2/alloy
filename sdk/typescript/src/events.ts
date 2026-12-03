import { AlloyError, invalid, protocol } from "./errors.js";
import { eventName, record, validName, wire } from "./protocol.js";
import {
  discard,
  readJSON,
  Transport,
  type RequestOptions,
} from "./transport.js";

export type JSONValue =
  | null
  | boolean
  | number
  | string
  | readonly JSONValue[]
  | { readonly [key: string]: JSONValue };

/** Payload shape is application-owned. T is a compile-time assertion, not schema validation. */
export interface Event<T = JSONValue> {
  readonly id: string;
  readonly subject: string;
  readonly producer: string;
  readonly correlationId: string;
  readonly causationId?: string;
  readonly publishedAt: string;
  readonly payload: T;
}

export interface EventContext {
  readonly signal: AbortSignal;
  /** Publish on this same node with this delivery's correlation and causation. */
  publish(subject: string, payload: JSONValue): Promise<string>;
}

/** Resolve to ACK, throw/reject to fail. Honor context.signal and deduplicate side effects by event.id. */
export type EventHandler<T = JSONValue> = (
  event: Event<T>,
  context: EventContext,
) => void | Promise<void>;

interface Contract {
  name: string;
  subject: string;
}
interface Lineage {
  correlationId: string;
  causationId: string;
}
interface Delivery {
  event: Event;
  lease: string;
  expiresAt: number;
}

function serialize(payload: JSONValue): string {
  try {
    const encoded = JSON.stringify(payload, (_key, value: unknown) => {
      if (
        value === undefined ||
        typeof value === "function" ||
        typeof value === "symbol" ||
        typeof value === "bigint" ||
        (typeof value === "number" && !Number.isFinite(value))
      )
        throw new Error();
      return value;
    });
    if (encoded === undefined)
      invalid("Event payload must be JSON serializable");
    // Match encoding/json's HTML-safe encoding before measuring. Otherwise Go's
    // delivery encoder can expand an accepted payload past both SDKs' read cap.
    const compatible = encoded.replace(
      /[<>&\u2028\u2029]/g,
      (character) =>
        "\\u" + character.charCodeAt(0).toString(16).padStart(4, "0"),
    );
    if (new TextEncoder().encode(compatible).byteLength > wire.maxPayloadBytes)
      invalid("Event payload exceeds 512 KiB");
    return compatible;
  } catch (error) {
    if (error instanceof AlloyError) throw error;
    return invalid("Event payload must be JSON serializable");
  }
}

function timestamp(value: unknown): number {
  if (
    typeof value !== "string" ||
    !/^\d{4}-\d\d-\d\dT\d\d:\d\d:\d\d(?:\.\d+)?(?:Z|[+-]\d\d:\d\d)$/.test(value)
  )
    protocol();
  const time = Date.parse(value);
  if (!Number.isFinite(time)) protocol();
  return time;
}

export function parseDelivery(value: unknown, subject: string): Delivery {
  const d = record(value);
  const e = record(d.event);
  try {
    eventName(d.lease);
    eventName(e.id);
    eventName(e.correlationId);
    if (e.causationId !== undefined) eventName(e.causationId);
  } catch {
    return protocol();
  }
  if (e.subject !== subject || !validName(e.producer) || !("payload" in e))
    protocol();
  timestamp(e.publishedAt);
  return {
    event: Object.freeze({
      id: e.id as string,
      subject,
      producer: e.producer,
      correlationId: e.correlationId as string,
      ...(e.causationId === undefined
        ? {}
        : { causationId: e.causationId as string }),
      publishedAt: e.publishedAt as string,
      payload: e.payload as JSONValue,
    }),
    lease: d.lease as string,
    expiresAt: timestamp(d.expiresAt),
  };
}

/** Internal shared HTTP implementation; no sockets, timers or filesystem work on construction. */
export class EventClient {
  #transport: Transport;

  constructor(transport: Transport) {
    this.#transport = transport;
  }

  async publish(
    subject: string,
    payload: JSONValue,
    options?: RequestOptions,
    lineage?: Lineage,
  ): Promise<string> {
    eventName(subject);
    const encoded = serialize(payload);
    // Serialize payload once: toJSON hooks must not run again after the size check.
    const fields = JSON.stringify({ subject, ...lineage });
    const body = fields.slice(0, -1) + ',"payload":' + encoded + "}";
    const result = record(
      await this.#transport.request(
        wire.publishPath,
        body,
        201,
        (r) => readJSON(r, 2048),
        options,
        wire.pollMilliseconds + 5000,
      ),
    );
    try {
      eventName(result.id);
    } catch {
      return protocol();
    }
    return result.id;
  }

  async subscribe<T>(
    name: string,
    subject: string,
    options?: RequestOptions,
  ): Promise<Subscription<T>> {
    eventName(name);
    eventName(subject);
    const contract = Object.freeze({ name, subject });
    await this.#transport.request(
      wire.subscribePath,
      JSON.stringify(contract),
      204,
      discard,
      options,
      wire.pollMilliseconds + 5000,
    );
    return new Subscription<T>(this, contract);
  }

  async listen<T>(
    contract: Contract,
    handler: EventHandler<T>,
    signal?: AbortSignal,
  ): Promise<void> {
    while (!signal?.aborted) {
      let delivery: Delivery | undefined;
      try {
        delivery = await this.#transport.request(
          wire.claimPath,
          JSON.stringify(contract),
          [200, 204],
          async (response) => {
            if (response.status === 204) {
              await discard(response);
              return undefined;
            }
            return parseDelivery(
              await readJSON(response, wire.maxPayloadBytes + 2048),
              contract.subject,
            );
          },
          signal ? { signal } : {},
          wire.pollMilliseconds + 5000,
        );
      } catch (error) {
        if (signal?.aborted) return;
        throw error;
      }
      if (delivery) await this.#handle(contract, handler, delivery, signal);
    }
  }

  async #handle<T>(
    contract: Contract,
    handler: EventHandler<T>,
    delivery: Delivery,
    signal?: AbortSignal,
  ): Promise<void> {
    const deadline = new AbortController();
    const remaining = delivery.expiresAt - Date.now() - 2000;
    const timer = setTimeout(
      () => deadline.abort(),
      Math.max(0, Math.min(2 ** 31 - 1, remaining)),
    );
    if (remaining <= 0) deadline.abort();
    const handlerSignal = signal
      ? AbortSignal.any([signal, deadline.signal])
      : deadline.signal;
    const lineage = {
      correlationId: delivery.event.correlationId,
      causationId: delivery.event.id,
    };
    let outcome = "release";
    try {
      if (!handlerSignal.aborted) {
        outcome = "fail";
        try {
          await handler(
            delivery.event as Event<T>,
            Object.freeze({
              signal: handlerSignal,
              publish: (subject: string, payload: JSONValue) =>
                this.publish(
                  subject,
                  payload,
                  { signal: handlerSignal },
                  lineage,
                ),
            }),
          );
          if (!handlerSignal.aborted) outcome = "ack";
        } catch {
          // Exception contents can contain private payload data; never send them.
        }
      }
    } finally {
      clearTimeout(timer);
      deadline.abort();
    }
    if (signal?.aborted) outcome = "release";
    const finishBudget = Math.min(3000, delivery.expiresAt - Date.now());
    if (finishBudget <= 0) return;
    try {
      await this.#transport.request(
        wire.finishPath,
        JSON.stringify({ ...contract, lease: delivery.lease, outcome }),
        204,
        discard,
        {},
        finishBudget,
      );
    } catch (error) {
      if (
        signal?.aborted ||
        Date.now() >= delivery.expiresAt ||
        (error instanceof AlloyError && error.status === 409)
      )
        return;
      throw error;
    }
  }
}

/** Durable inbox owned by the authenticated client. Run serially; supervision is application-owned. */
export class Subscription<T = JSONValue> {
  #client: EventClient;
  #contract: Contract;
  #running = false;

  constructor(client: EventClient, contract: Contract) {
    this.#client = client;
    this.#contract = contract;
  }

  get name(): string {
    return this.#contract.name;
  }
  get subject(): string {
    return this.#contract.subject;
  }

  async run(
    handler: EventHandler<T>,
    options: RequestOptions = {},
  ): Promise<void> {
    if (typeof handler !== "function") invalid("An event handler is required");
    if (this.#running) invalid("Event subscription is already running");
    this.#running = true;
    try {
      await this.#client.listen(this.#contract, handler, options.signal);
    } finally {
      this.#running = false;
    }
  }

  toJSON() {
    return { type: "Subscription", name: this.name, subject: this.subject };
  }
}
