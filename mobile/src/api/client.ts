import type { BrowseBucket, DeviceInfo, Listing } from "./types";

export const REVOKED = "Device token is invalid or revoked";

export class ApiError extends Error {
  status: number;
  constructor(status: number, message: string) {
    super(message);
    this.name = "ApiError";
    this.status = status;
  }
}

/** True only for the server's explicit "token revoked" answer, not any 401. */
export function isRevoked(e: unknown): boolean {
  return e instanceof ApiError && e.status === 401 && e.message === REVOKED;
}

export function createClient(origin: string, token?: string, fetchImpl: typeof fetch = fetch) {
  async function call<T>(path: string, init: RequestInit = {}): Promise<T> {
    const headers: Record<string, string> = { Accept: "application/json" };
    if (init.body) headers["Content-Type"] = "application/json";
    if (token) headers.Authorization = `Bearer ${token}`;
    const res = await fetchImpl(`${origin}${path}`, { ...init, headers });
    if (!res.ok) {
      let message = `Request failed (${res.status})`;
      try {
        const body = await res.json();
        if (body && typeof body.error === "string") message = body.error;
      } catch {
        // keep the generic message
      }
      throw new ApiError(res.status, message);
    }
    if (res.status === 204) return undefined as T;
    return (await res.json()) as T;
  }

  return {
    health: () => call<{ status: string; version: string }>("/api/v2/health"),
    pair: (code: string, name: string) =>
      call<{ id: string; token: string }>("/api/v2/device/pair", {
        method: "POST",
        body: JSON.stringify({ code, name, platform: "android" }),
      }),
    me: () => call<DeviceInfo>("/api/v2/device/me"),
    forget: () => call<void>("/api/v2/device/me", { method: "DELETE" }),
    buckets: async () =>
      (await call<{ buckets: BrowseBucket[] }>("/api/v2/device/browse/buckets")).buckets,
    list: (bucketId: string, folderId?: string, cursor?: string) => {
      const q = new URLSearchParams();
      if (folderId) q.set("folder", folderId);
      if (cursor) q.set("cursor", cursor);
      const qs = q.toString();
      return call<Listing>(
        `/api/v2/device/browse/buckets/${encodeURIComponent(bucketId)}${qs ? `?${qs}` : ""}`,
      );
    },
    download: (fileId: string) =>
      call<{ url: string; expiresAt: string; name: string }>(
        `/api/v2/device/browse/files/${encodeURIComponent(fileId)}/download`,
        { method: "POST" },
      ),
  };
}

export type Client = ReturnType<typeof createClient>;
