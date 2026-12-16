export class ApiError extends Error {
  status: number;
  code?: string;
  /** The whole parsed error body, e.g. existingId or missingParts. */
  extra: Record<string, unknown>;
  constructor(status: number, message: string, code?: string, extra: Record<string, unknown> = {}) {
    super(message);
    this.name = "ApiError";
    this.status = status;
    this.code = code;
    this.extra = extra;
  }
}

export const queryKeys = {
  me: ["me"],
  setup: ["setup"],
  buckets: ["buckets"],
  stats: ["stats"],
  bucket: (id: string) => ["bucket", id] as const,
  items: (bucketId: string, folderId: string | null) => ["items", bucketId, folderId] as const,
  search: (bucketId: string, q: string) => ["search", bucketId, q] as const,
  trash: (bucketId: string) => ["trash", bucketId] as const,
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

async function request(
  path: string,
  init: RequestInitLite,
  opts: { skipUnauthorized?: boolean },
): Promise<Response> {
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
    let extra: Record<string, unknown> = {};
    if (res.headers.get("Content-Type")?.includes("application/json")) {
      try {
        const data = (await res.json()) as Record<string, unknown>;
        extra = data;
        if (typeof data.error === "string" && data.error) message = data.error;
        if (typeof data.code === "string") code = data.code;
      } catch {
        // keep the generic message
      }
    }
    if (res.status === 401 && !opts.skipUnauthorized) onUnauthorized();
    throw new ApiError(res.status, message, code, extra);
  }
  return res;
}

/** path is relative to /api/v2. A 204 resolves undefined. */
export async function api<T>(
  path: string,
  init: RequestInitLite = {},
  opts: { skipUnauthorized?: boolean } = {},
): Promise<T> {
  const res = await request(path, init, opts);
  if (res.status === 204) return undefined as T;
  return (await res.json()) as T;
}

/** Like api, but also returns the status, for endpoints where a 207 means partial success. */
export async function apiStatus<T>(
  path: string,
  init: RequestInitLite = {},
  opts: { skipUnauthorized?: boolean } = {},
): Promise<{ status: number; data: T }> {
  const res = await request(path, init, opts);
  if (res.status === 204) return { status: 204, data: undefined as T };
  return { status: res.status, data: (await res.json()) as T };
}
