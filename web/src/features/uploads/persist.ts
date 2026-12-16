/** A multipart upload remembered across page loads, so it can be resumed once its file is picked again. */
export type SavedUpload = {
  uploadId: string;
  bucketId: string;
  folderId: string | null;
  /** The picked file's own name (the server may have renamed the upload). */
  name: string;
  size: number;
  lastModified: number;
  startedAt: number;
};

export type Persist = {
  saveUpload: (s: SavedUpload) => void;
  removeSaved: (uploadId: string) => void;
  listSaved: () => SavedUpload[];
};

const KEY = "fb-uploads";
// Multipart sessions live 7 days on the server.
const MAX_AGE = 7 * 24 * 60 * 60 * 1000;

function read(): SavedUpload[] {
  try {
    const data: unknown = JSON.parse(localStorage.getItem(KEY) ?? "[]");
    return Array.isArray(data) ? (data as SavedUpload[]) : [];
  } catch {
    return [];
  }
}

function write(list: SavedUpload[]): void {
  try {
    if (list.length) localStorage.setItem(KEY, JSON.stringify(list));
    else localStorage.removeItem(KEY);
  } catch {
    // storage full or blocked: resuming after reload just won't be offered
  }
}

export function listSaved(): SavedUpload[] {
  const all = read();
  const fresh = all.filter((s) => Date.now() - s.startedAt <= MAX_AGE);
  if (fresh.length !== all.length) write(fresh);
  return fresh;
}

export function saveUpload(s: SavedUpload): void {
  write([...listSaved().filter((x) => x.uploadId !== s.uploadId), s]);
}

export function removeSaved(uploadId: string): void {
  const all = listSaved();
  const rest = all.filter((x) => x.uploadId !== uploadId);
  if (rest.length !== all.length) write(rest);
}

export const localPersist: Persist = { saveUpload, removeSaved, listSaved };
