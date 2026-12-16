import { api } from "./client";
import type { FileItem } from "./files";

export type Upload = {
  id: string;
  fileId: string;
  bucketId: string;
  folderId: string | null;
  name: string;
  key: string;
  size: number;
  type: string;
  replace: boolean;
  mode: "single" | "multipart";
  partSize?: number;
  partCount?: number;
  url?: string;
  parts?: { number: number; url: string }[];
  uploaded?: { number: number; etag: string; size: number }[];
  urlExpiresAt: string;
  expiresAt: string;
};

export type StartUploadInput = {
  name: string;
  size: number;
  type?: string;
  folderId?: string | null;
  onConflict?: "rename" | "fail" | "replace";
};

export async function startUpload(bucketId: string, input: StartUploadInput): Promise<Upload> {
  return (await api<{ upload: Upload }>(`/buckets/${encodeURIComponent(bucketId)}/uploads`, { method: "POST", body: input })).upload;
}

/** Fresh presigned URLs. Multipart: the listed part numbers (max 500), else the first 100. */
export async function signParts(uploadId: string, parts?: number[]): Promise<Upload> {
  return (
    await api<{ upload: Upload }>(`/uploads/${encodeURIComponent(uploadId)}/sign`, {
      method: "POST",
      body: parts ? { parts } : undefined,
    })
  ).upload;
}

export async function getUpload(uploadId: string): Promise<Upload> {
  return (await api<{ upload: Upload }>(`/uploads/${encodeURIComponent(uploadId)}`)).upload;
}

export async function completeUpload(uploadId: string): Promise<FileItem> {
  return (await api<{ file: FileItem }>(`/uploads/${encodeURIComponent(uploadId)}/complete`, { method: "POST" })).file;
}

export async function abortUpload(uploadId: string): Promise<void> {
  await api<void>(`/uploads/${encodeURIComponent(uploadId)}`, { method: "DELETE" });
}
