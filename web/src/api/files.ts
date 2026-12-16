import { api, apiStatus } from "./client";
import type { Access } from "./buckets";

export type Crumb = { id: string; name: string };
export type Share = { token: string; expiresAt: string | null };
export type BucketRef = { id: string; name: string; access: Access };

export type FileItem = {
  id: string;
  bucketId: string;
  folderId: string | null;
  name: string;
  type: string;
  size: number;
  key: string;
  uploadedById: string;
  uploadedBy: string;
  share: Share | null;
  createdAt: string;
  updatedAt: string;
};

export type FolderItem = {
  id: string;
  bucketId: string;
  parentId: string | null;
  name: string;
  size: number;
  items: number;
  createdById: string;
  share: Share | null;
  createdAt: string;
  updatedAt: string;
};

export type Listing = {
  bucket: BucketRef;
  folder: FolderItem | null;
  path: Crumb[];
  folders: FolderItem[];
  files: FileItem[];
  next: string;
};

export type FailedFile = { id: string; path: string; error: string };
export type DeleteResult = {
  trashed: boolean;
  purgeAt?: string;
  deletedFiles: number;
  deletedFolders: number;
  failed: FailedFile[];
};

export async function listItems(
  bucketId: string,
  opts: { folderId?: string | null; cursor?: string; limit?: number; signal?: AbortSignal } = {},
): Promise<Listing> {
  const q = new URLSearchParams();
  if (opts.folderId) q.set("folderId", opts.folderId);
  if (opts.limit) q.set("limit", String(opts.limit));
  if (opts.cursor) q.set("cursor", opts.cursor);
  const qs = q.toString();
  return api<Listing>(`/buckets/${encodeURIComponent(bucketId)}/items${qs ? `?${qs}` : ""}`, { signal: opts.signal });
}

/** Follows `next` until the last page. Folders, path and bucket come from the first page. */
export async function listAllItems(
  bucketId: string,
  folderId: string | null,
  signal?: AbortSignal,
): Promise<Listing> {
  const first = await listItems(bucketId, { folderId, limit: 2000, signal });
  const files = [...first.files];
  let next = first.next;
  while (next) {
    const page = await listItems(bucketId, { folderId, limit: 2000, cursor: next, signal });
    files.push(...page.files);
    next = page.next;
  }
  return { ...first, files, next: "" };
}

export async function searchBucket(
  bucketId: string,
  q: string,
): Promise<{ bucket: BucketRef; folders: FolderItem[]; files: FileItem[] }> {
  return api(`/buckets/${encodeURIComponent(bucketId)}/search?q=${encodeURIComponent(q)}`);
}

export async function createFolder(
  bucketId: string,
  input: { name: string; parentId?: string | null },
): Promise<FolderItem> {
  return (await api<{ folder: FolderItem }>(`/buckets/${encodeURIComponent(bucketId)}/folders`, { method: "POST", body: input })).folder;
}

/** Find-or-create each segment of "Photos/2026"; returns the last folder (HTTP 200 or 201). */
export async function createFolderPath(
  bucketId: string,
  path: string,
  parentId: string | null,
): Promise<FolderItem> {
  const { data } = await apiStatus<{ folder: FolderItem; created: number }>(`/buckets/${encodeURIComponent(bucketId)}/folders`, {
    method: "POST",
    body: { path, parentId },
  });
  return data.folder;
}

export async function getFile(id: string): Promise<FileItem & { path: Crumb[]; bucket: BucketRef }> {
  return (await api<{ file: FileItem & { path: Crumb[]; bucket: BucketRef } }>(`/files/${encodeURIComponent(id)}`)).file;
}

export async function renameFile(id: string, name: string): Promise<FileItem> {
  return (await api<{ file: FileItem }>(`/files/${encodeURIComponent(id)}`, { method: "PATCH", body: { name } })).file;
}

/** folderId null moves to the bucket root. */
export async function moveFile(id: string, folderId: string | null): Promise<FileItem> {
  return (await api<{ file: FileItem }>(`/files/${encodeURIComponent(id)}`, { method: "PATCH", body: { folderId } })).file;
}

export async function renameFolder(id: string, name: string): Promise<FolderItem> {
  return (await api<{ folder: FolderItem }>(`/folders/${encodeURIComponent(id)}`, { method: "PATCH", body: { name } })).folder;
}

/** parentId null moves to the bucket root. */
export async function moveFolder(id: string, parentId: string | null): Promise<FolderItem> {
  return (await api<{ folder: FolderItem }>(`/folders/${encodeURIComponent(id)}`, { method: "PATCH", body: { parentId } })).folder;
}

export async function deleteFile(
  id: string,
  opts: { permanent?: boolean } = {},
): Promise<{ status: number; result: DeleteResult }> {
  const { status, data } = await apiStatus<DeleteResult>(`/files/${encodeURIComponent(id)}${opts.permanent ? "?permanent=1" : ""}`, {
    method: "DELETE",
  });
  return { status, result: data };
}

/** Resolves on 207 too: some objects failed, see result.failed. */
export async function deleteFolder(
  id: string,
  opts: { permanent?: boolean } = {},
): Promise<{ status: number; result: DeleteResult }> {
  const { status, data } = await apiStatus<DeleteResult>(`/folders/${encodeURIComponent(id)}${opts.permanent ? "?permanent=1" : ""}`, {
    method: "DELETE",
  });
  return { status, result: data };
}

/** A plain-navigation URL: the server 302s to a presigned S3 URL. */
export function downloadUrl(fileId: string, opts: { inline?: boolean } = {}): string {
  return `/api/v2/files/${encodeURIComponent(fileId)}/download?redirect=1${opts.inline ? "&inline=1" : ""}`;
}

/** Streams through the server; open by navigation, never fetch. */
export function zipUrl(folderId: string): string {
  return `/api/v2/folders/${encodeURIComponent(folderId)}/zip`;
}
