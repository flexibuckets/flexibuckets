import { api, apiStatus } from "./client";
import type { BucketRef, Crumb, DeleteResult, FileItem, FolderItem } from "./files";

export type TrashItem = {
  kind: "file" | "folder";
  id: string;
  name: string;
  size: number;
  files: number;
  trashedAt: string;
  trashedBy: { id: string; name: string };
  purgeAt: string | null;
  restoreTo: Crumb[];
};

export type TrashListing = { bucket: BucketRef; items: TrashItem[]; next: string };
export type EmptyResult = DeleteResult & { items: number; truncated: boolean };

/** Follows `next` until the last page. */
export async function listAllTrash(bucketId: string, signal?: AbortSignal): Promise<TrashListing> {
  const get = (cursor: string) =>
    api<TrashListing>(`/buckets/${encodeURIComponent(bucketId)}/trash?limit=2000${cursor ? `&cursor=${encodeURIComponent(cursor)}` : ""}`, { signal });
  const first = await get("");
  const items = [...first.items];
  let next = first.next;
  while (next) {
    const page = await get(next);
    items.push(...page.items);
    next = page.next;
  }
  return { ...first, items, next: "" };
}

export async function restoreItem(
  kind: "file" | "folder",
  id: string,
): Promise<{ kind: "file" | "folder"; file?: FileItem; folder?: FolderItem }> {
  return api(`/trash/${kind}s/${encodeURIComponent(id)}/restore`, { method: "POST" });
}

/** Resolves on 207 too: some files failed, see result.failed. */
export async function purgeItem(
  kind: "file" | "folder",
  id: string,
): Promise<{ status: number; result: DeleteResult }> {
  const { status, data } = await apiStatus<DeleteResult>(`/trash/${kind}s/${encodeURIComponent(id)}`, { method: "DELETE" });
  return { status, result: data };
}

/** At most 500 top-level items per call; call again while result.truncated. */
export async function emptyTrash(bucketId: string): Promise<{ status: number; result: EmptyResult }> {
  const { status, data } = await apiStatus<EmptyResult>(`/buckets/${encodeURIComponent(bucketId)}/trash`, { method: "DELETE" });
  return { status, result: data };
}
