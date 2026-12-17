import { Directory, File, Paths } from "expo-file-system";

/** The signed storage URL could not be fetched from this phone. */
export class StorageUnreachable extends Error {
  constructor(message = "Storage is unreachable") {
    super(message);
    this.name = "StorageUnreachable";
  }
}

function downloadsDir(): Directory {
  return new Directory(Paths.cache, "downloads");
}

/** Deletes everything left in cache/downloads. Safe to call when it does not exist. */
export function cleanDownloads(): void {
  try {
    const dir = downloadsDir();
    if (!dir.exists) return;
    for (const entry of dir.list()) entry.delete();
  } catch {
    // Best effort: a stale cache file is not worth failing the app over.
  }
}

/** True when the phone has room for a file of this size (or free space is unknown). */
export function hasSpaceFor(bytes: number): boolean {
  try {
    const free = Paths.availableDiskSpace;
    return typeof free !== "number" || free <= 0 || free > bytes;
  } catch {
    return true;
  }
}

function safeName(name: string): string {
  const s = name.replace(/[\\/:*?"<>|\u0000-\u001f]/g, "_").replace(/^\.+/, "_").trim();
  return s || "download";
}

/** Downloads a signed URL into cache/downloads/<name>, removing earlier downloads first. */
export async function downloadFile(
  url: string,
  name: string,
  onProgress: (done: number, total: number) => void,
): Promise<{ uri: string }> {
  cleanDownloads();
  const dir = downloadsDir();
  dir.create({ idempotent: true, intermediates: true });
  const dest = new File(dir, safeName(name));
  try {
    const file = await File.downloadFileAsync(url, dest, {
      idempotent: true,
      onProgress: (p) => onProgress(p.bytesWritten, p.totalBytes),
    });
    return { uri: file.uri };
  } catch {
    // Never carry the original error: it can embed the signed URL.
    throw new StorageUnreachable();
  }
}
