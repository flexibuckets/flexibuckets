export class ApiError extends Error {
  status: number;
  code?: string;
  constructor(status: number, message: string, code?: string) {
    super(message);
    this.name = "ApiError";
    this.status = status;
    this.code = code;
  }
}

export const queryKeys = {
  me: ["me"],
  setup: ["setup"],
  buckets: ["buckets"],
  stats: ["stats"],
} as const;

let onUnauthorized: () => void = () => {};

/** Called once for a 401 from any call that doesn't opt out. */
export function setUnauthorizedHandler(fn: () => void): void {
  onUnauthorized = fn;
}

export type RequestInitLite = {
  method?: string;
  body?: unknown;
  signal?: AbortSignal;
};

/** path is relative to /api/v2. A 204 resolves undefined. */
export async function api<T>(
  path: string,
  init: RequestInitLite = {},
  opts: { skipUnauthorized?: boolean } = {},
): Promise<T> {
  const headers: Record<string, string> = {};
  let body: string | undefined;
  if (init.body !== undefined) {
    headers["Content-Type"] = "application/json";
    body = JSON.stringify(init.body);
  } else if (init.method && init.method !== "GET") {
    // Unsafe calls need a JSON content type even without a body, or the server returns 415.
    headers["Content-Type"] = "application/json";
  }
  const res = await fetch(`/api/v2${path}`, {
    method: init.method ?? "GET",
    headers,
    credentials: "same-origin",
    body,
    signal: init.signal,
  });
  if (!res.ok) {
    let message = `Something went wrong (${res.status})`;
    let code: string | undefined;
    if (res.headers.get("Content-Type")?.includes("application/json")) {
      try {
        const data = (await res.json()) as { error?: unknown; code?: unknown };
        if (typeof data.error === "string" && data.error) message = data.error;
        if (typeof data.code === "string") code = data.code;
      } catch {
        // keep the generic message
      }
    }
    if (res.status === 401 && !opts.skipUnauthorized) onUnauthorized();
    throw new ApiError(res.status, message, code);
  }
  if (res.status === 204) return undefined as T;
  return (await res.json()) as T;
}
