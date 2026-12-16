import type { FolderItem } from "@/api/files";
import { createFolderPath } from "@/api/files";
import { queryKeys } from "@/api/client";
import { queryClient } from "@/lib/query-client";
import { uploadEngine } from "./store";

export type UploadEntry = { file: File; relPath: string };

type FsEntry = {
  isFile: boolean;
  isDirectory: boolean;
  name: string;
  file?: (ok: (f: File) => void, fail: (e: unknown) => void) => void;
  createReader?: () => { readEntries: (ok: (e: FsEntry[]) => void, fail: (e: unknown) => void) => void };
};

function readFile(entry: FsEntry): Promise<File> {
  return new Promise((ok, fail) => entry.file!(ok, fail));
}

/** readEntries returns a batch at a time (about 100 in Chrome); an empty batch means done. */
async function readAll(entry: FsEntry): Promise<FsEntry[]> {
  const reader = entry.createReader!();
  const out: FsEntry[] = [];
  for (;;) {
    const batch = await new Promise<FsEntry[]>((ok, fail) => reader.readEntries(ok, fail));
    if (batch.length === 0) return out;
    out.push(...batch);
  }
}

async function walk(entry: FsEntry, prefix: string, out: UploadEntry[]): Promise<void> {
  if (entry.isFile) {
    out.push({ file: await readFile(entry), relPath: prefix + entry.name });
  } else if (entry.isDirectory) {
    for (const child of await readAll(entry)) await walk(child, `${prefix}${entry.name}/`, out);
  }
}

/**
 * Files with their path relative to the drop (or picked folder), e.g. "a/b/c.txt".
 * Accepts a drop's item list, or Files from an input (using webkitRelativePath when set).
 */
export async function collectEntries(items: DataTransferItemList | File[]): Promise<UploadEntry[]> {
  if (Array.isArray(items)) {
    return items.map((file) => ({ file, relPath: file.webkitRelativePath || file.name }));
  }
  // Entries must be taken synchronously: the list is emptied once the drop handler yields.
  const taken: { entry: FsEntry | null; file: File | null }[] = [];
  for (let i = 0; i < items.length; i++) {
    const item = items[i];
    if (item.kind !== "file") continue;
    taken.push({
      entry: (item.webkitGetAsEntry?.() as FsEntry | null) ?? null,
      file: item.getAsFile(),
    });
  }
  const out: UploadEntry[] = [];
  for (const { entry, file } of taken) {
    if (entry) await walk(entry, "", out);
    else if (file) out.push({ file, relPath: file.name });
  }
  return out;
}

function dirOf(relPath: string): string {
  const i = relPath.lastIndexOf("/");
  return i < 0 ? "" : relPath.slice(0, i);
}

/** Every folder the entries need, each once, shortest first ("a" before "a/b"). */
export function planFolders(entries: UploadEntry[]): string[] {
  const dirs = new Set<string>();
  for (const { relPath } of entries) {
    const parts = dirOf(relPath).split("/").filter(Boolean);
    for (let i = 1; i <= parts.length; i++) dirs.add(parts.slice(0, i).join("/"));
  }
  return [...dirs].sort((a, b) => a.split("/").length - b.split("/").length || a.localeCompare(b));
}

type Deps = {
  createFolderPath: (bucketId: string, path: string, parentId: string | null) => Promise<Pick<FolderItem, "id">>;
  add: typeof uploadEngine.add;
  invalidate: (bucketId: string, folderId: string | null) => void;
};

/** Create the folders the entries live in (once each), then queue the files into them. */
export async function uploadEntries(
  bucketId: string,
  folderId: string | null,
  entries: UploadEntry[],
  deps: Deps = {
    createFolderPath,
    add: (f) => uploadEngine.add(f),
    invalidate: (b, f) => void queryClient.invalidateQueries({ queryKey: queryKeys.items(b, f) }),
  },
): Promise<void> {
  if (entries.length === 0) return;
  const ids = new Map<string, string | null>([["", folderId]]);
  const dirs = planFolders(entries);
  for (const dir of dirs) {
    ids.set(dir, (await deps.createFolderPath(bucketId, dir, folderId)).id);
  }
  // Finished jobs only refresh their own folder, so the new top-level folders need a refresh here.
  if (dirs.length > 0) deps.invalidate(bucketId, folderId);
  deps.add(entries.map(({ file, relPath }) => ({ file, bucketId, folderId: ids.get(dirOf(relPath)) ?? folderId })));
}
