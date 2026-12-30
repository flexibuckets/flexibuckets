import { api } from "./client";

export type Permission = "READ_ONLY" | "READ_WRITE" | "FULL_ACCESS";
export type S3Provider =
  | "CLOUDFLARE" | "MINIO" | "FLYTIGRIS" | "WASABI" | "TEBI"
  | "IDRIVE" | "BACKBLAZE" | "STORJ" | "HETZNER" | "VULTR";

/** Providers whose S3 API cannot set CORS. The server has no endpoint listing them. */
export const NO_CORS_PROVIDERS: readonly S3Provider[] = ["BACKBLAZE", "IDRIVE", "STORJ"];

export type Access = { role: "owner" | "team"; permission: Permission };

export type Bucket = {
  id: string;
  name: string;
  bucket: string;
  endpoint: string;
  region: string;
  provider?: S3Provider;
  accessKeyHint: string;
  /** Returned only by createBucket, from the connection-time listing. */
  hasObjects?: boolean;
  access: Access;
  team: { id: string; name: string } | null;
  createdAt: string;
  updatedAt: string;
};

export type BucketDetail = Bucket & { counts: { files: number; folders: number } };

export type BucketInput = {
  bucket: string;
  endpoint: string;
  region?: string;
  provider?: S3Provider | "";
  accessKey: string;
  secretKey: string;
};

export type BucketPatch = {
  endpoint?: string | null;
  region?: string | null;
  provider?: S3Provider | "" | null;
  accessKey?: string | null;
  secretKey?: string | null;
};

export type CORSResult = { applied: boolean; origins?: string[]; reason?: string };

export async function listBuckets(): Promise<Bucket[]> {
  return (await api<{ buckets: Bucket[] }>("/buckets")).buckets;
}

export async function getBucket(id: string): Promise<BucketDetail> {
  return (await api<{ bucket: BucketDetail }>(`/buckets/${encodeURIComponent(id)}`)).bucket;
}

export async function verifyBucket(input: BucketInput): Promise<void> {
  await api<{ ok: true }>("/buckets/verify", { method: "POST", body: input });
}

export async function createBucket(input: BucketInput): Promise<{ bucket: Bucket; cors: CORSResult }> {
  return api<{ bucket: Bucket; cors: CORSResult }>("/buckets", { method: "POST", body: input });
}

export type ImportReport = {
  importedFiles: number;
  importedFolders: number;
  importedBytes: number;
  skipped: number;
  /** Files added by earlier syncs that got their original date back. Missing from older servers. */
  retimedFiles?: number;
  truncated: boolean;
};

export function importBucket(id: string, signal: AbortSignal): Promise<ImportReport> {
  return api<ImportReport>(`/buckets/${encodeURIComponent(id)}/import`, { method: "POST", signal });
}

export async function updateBucket(id: string, patch: BucketPatch): Promise<Bucket> {
  return (await api<{ bucket: Bucket }>(`/buckets/${encodeURIComponent(id)}`, { method: "PATCH", body: patch })).bucket;
}

export async function deleteBucket(id: string): Promise<void> {
  await api<void>(`/buckets/${encodeURIComponent(id)}`, { method: "DELETE" });
}

/** Replaces the bucket's CORS rule with the web UI origin (the server picks it). */
export async function applyCors(id: string): Promise<CORSResult> {
  return api<CORSResult>(`/buckets/${encodeURIComponent(id)}/cors`, { method: "POST" });
}

export function canWrite(p: Permission): boolean {
  return p !== "READ_ONLY";
}

export function canDeleteFile(access: { permission: Permission }, file: { uploadedById: string }, meId: string): boolean {
  if (access.permission === "FULL_ACCESS") return true;
  return access.permission === "READ_WRITE" && file.uploadedById === meId;
}

export function canDeleteFolder(access: { permission: Permission }): boolean {
  return access.permission === "FULL_ACCESS";
}
