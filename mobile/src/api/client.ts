import type { BrowseBucket, DeviceInfo, Listing, Upload, WriteBucket } from "./types";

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

// React Native's fetch has no timeout: a server behind a firewall that drops
// packets leaves a request hanging for minutes. These are plain JSON calls, so
// a working server answers well within this.
export const REQUEST_TIMEOUT_MS = 20_000;
// Finishing an upload makes storage join every part, which takes longer for big files.
export const COMPLETE_TIMEOUT_MS = 5 * 60_000;

export function createClient(origin: string, token?: string, fetchImpl: typeof fetch = fetch) {
  async function call<T>(path: string, init: RequestInit = {}, timeout = REQUEST_TIMEOUT_MS): Promise<T> {
    const abort = new AbortController();
    const timer = setTimeout(() => abort.abort(), timeout);
    try {
      return await send<T>(path, init, abort.signal);
    } catch (e) {
      // Not an ApiError, so screens say the server can't be reached.
      if (abort.signal.aborted && !(e instanceof ApiError)) throw new Error("The server took too long to answer");
      throw e;
    } finally {
      clearTimeout(timer);
    }
  }

  async function send<T>(path: string, init: RequestInit, signal: AbortSignal): Promise<T> {
    const headers: Record<string, string> = { Accept: "application/json" };
    if (init.body) headers["Content-Type"] = "application/json";
    if (token) headers.Authorization = `Bearer ${token}`;
    const res = await fetchImpl(`${origin}${path}`, { ...init, headers, signal });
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
    list: (bucketId: string, folderId?: string, cursor?: string, limit?: number) => {
      const q = new URLSearchParams();
      if (folderId) q.set("folder", folderId);
      if (cursor) q.set("cursor", cursor);
      if (limit) q.set("limit", String(limit));
      const qs = q.toString();
      return call<Listing>(
        `/api/v2/device/browse/buckets/${encodeURIComponent(bucketId)}${qs ? `?${qs}` : ""}`,
      );
    },
    writable: async () => (await call<{ buckets: WriteBucket[] }>("/api/v2/device/buckets")).buckets,
    // Backups replace their earlier upload of the same path, like the desktop app.
    startUpload: async (bucketId: string, path: string, size: number, type: string) =>
      (await call<{ upload: Upload }>("/api/v2/device/uploads", {
        method: "POST", body: JSON.stringify({ bucketId, path, size, type }),
      })).upload,
    startCopy: async (bucketId: string, path: string, size: number, type: string) =>
      (await call<{ upload: Upload }>("/api/v2/device/uploads/copy", {
        method: "POST", body: JSON.stringify({ bucketId, path, size, type }),
      })).upload,
    status: async (id: string) =>
      (await call<{ upload: Upload }>(`/api/v2/device/uploads/${encodeURIComponent(id)}`)).upload,
    sign: async (id: string, parts: number[]) =>
      (await call<{ upload: Upload }>(`/api/v2/device/uploads/${encodeURIComponent(id)}/sign`, {
        method: "POST", body: JSON.stringify({ parts }),
      })).upload,
    complete: async (id: string) =>
      (await call<{ file: { name: string } }>(`/api/v2/device/uploads/${encodeURIComponent(id)}/complete`, {
        method: "POST",
      }, COMPLETE_TIMEOUT_MS)).file,
    abort: (id: string) =>
      call<void>(`/api/v2/device/uploads/${encodeURIComponent(id)}`, { method: "DELETE" }),
    preview: (fileId: string) =>
      call<{ url: string }>(`/api/v2/device/browse/files/${encodeURIComponent(fileId)}/preview`, { method: "POST" }),
    download: (fileId: string) =>
      call<{ url: string; expiresAt: string; name: string }>(
        `/api/v2/device/browse/files/${encodeURIComponent(fileId)}/download`,
        { method: "POST" },
      ),
  };
}

export type Client = ReturnType<typeof createClient>;
