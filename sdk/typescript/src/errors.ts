export type ErrorCode =
  | "invalid_argument"
  | "unauthorized"
  | "forbidden"
  | "http"
  | "transport"
  | "protocol"
  | "aborted"
  | "timeout";

/** Errors deliberately omit response bodies, credentials and transport causes. */
export class AlloyError extends Error {
  readonly code: ErrorCode;
  readonly status: number | undefined;

  constructor(code: ErrorCode, message: string, status?: number) {
    super(message);
    this.name = "AlloyError";
    this.code = code;
    this.status = status;
  }
}

export function rejected(status: number): AlloyError {
  return new AlloyError(
    status === 401 ? "unauthorized" : status === 403 ? "forbidden" : "http",
    `Alloy request rejected (HTTP ${status})`,
    status,
  );
}

export function invalid(message: string): never {
  throw new AlloyError("invalid_argument", message);
}

export function protocol(): never {
  throw new AlloyError("protocol", "Invalid Alloy response");
}
