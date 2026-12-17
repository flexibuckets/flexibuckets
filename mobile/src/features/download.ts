import { Directory, File, Paths } from "expo-file-system";

/** The signed storage URL could not be fetched from this phone. */
export class StorageUnreachable extends Error {
  constructor(message = "Storage is unreachable") {
    super(message);
    this.name = "StorageUnreachable";
  }
}

/** Storage answered the signed URL with an HTTP error. Only the status is kept. */
export class StorageRefused extends Error {
  status: number;
  constructor(status: number) {
    super(`Storage answered with HTTP ${status}`);
    this.name = "StorageRefused";
    this.status = status;
  }
}

/** What to tell the person when a download fails. */
export function downloadErrorCopy(e: StorageUnreachable | StorageRefused, host: string): string {
  if (e instanceof StorageRefused) {
    if (e.status === 403) return "Storage refused the download. The link may have expired, so try again.";
    if (e.status === 404) return "This file is missing from the bucket's storage";
    return `Storage returned an error (HTTP ${e.status}). Try again.`;
  }
  return `Can't reach this bucket's storage from this phone${host ? ` (${host})` : ""}`;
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
  options?: { id: string; signal: AbortSignal },
): Promise<{ uri: string }> {
  if (!options) cleanDownloads();
  const dir = options ? new Directory(downloadsDir(), options.id) : downloadsDir();
  dir.create({ idempotent: true, intermediates: true });
  const dest = new File(dir, safeName(name));
  try {
    const file = await File.downloadFileAsync(url, dest, {
      idempotent: true,
      signal: options?.signal,
      onProgress: (p) => onProgress(p.bytesWritten, p.totalBytes),
    });
    return { uri: file.uri };
  } catch (e) {
    // Android streams directly to the destination, even when the transfer fails.
    try {
      if (dest.exists) dest.delete();
    } catch {
      // Keep the download error. cleanDownloads retries on startup or the next download.
    }
    // Never carry the original error: it can embed the signed URL. Keep only the HTTP status.
    const status = /response has status: (\d{3})/.exec(e instanceof Error ? e.message : "");
    throw status ? new StorageRefused(Number(status[1])) : new StorageUnreachable();
  }
}
