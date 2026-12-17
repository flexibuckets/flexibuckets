import { ApiError, type Client } from "../api/client";
import type { Upload, WriteBucket } from "../api/types";

export type Source = {
  uri: string; name: string; size: number; modified: number; type: string; directory: boolean;
};

export function writableAt(bucket: WriteBucket, folder: string): boolean {
  return bucket.prefixes === null || bucket.prefixes.some(p => !p || folder === p || folder.startsWith(p + "/"));
}

export function validFolder(path: string) {
  return !path || path.split("/").every(p => p && p !== "." && p !== ".." && !/[\\\x00-\x1f]/.test(p) && p.trim() === p);
}

export function relativePath(...parts: string[]) {
  return parts.filter(Boolean).join("/");
}

export function sameFile(a: Source, b: Source) {
  return a.uri === b.uri && a.name === b.name && a.size === b.size && a.modified === b.modified;
}

// replace: a folder backup updates its earlier upload; one-off uploads keep both files.
export type Copy = { source: Source; bucket: string; path: string; uploadId?: string; replace?: boolean };
type Callbacks = {
  check: () => void;
  checkpoint: (id: string) => void;
  progress: (bytes: number) => void;
  put: (url: string, start: number, length: number, base: number) => Promise<number>;
  stat: (uri: string) => Promise<Source>;
};

// Only IDs are checkpointed. Ask storage which parts arrived before signing the rest.
export async function uploadCopy(client: Client, job: Copy, cb: Callbacks) {
  const { source, bucket, path } = job;
  const validate = async () => {
    cb.check();
    if (!sameFile(source, await cb.stat(source.uri))) throw new Error("The source changed. Select the file or scan the folder again.");
    cb.check();
  };
  await validate();
  if (source.size < 0 || !validFolder(path)) throw new Error("Check the file size and destination path.");
  let upload: Upload | undefined;
  if (job.uploadId) {
    try {
      upload = await client.status(job.uploadId);
    } catch (e) {
      if (!(e instanceof ApiError && e.status === 404)) throw e;
    }
  }
  cb.check();
  if (!upload) {
    const type = source.type || "application/octet-stream";
    upload = job.replace ? await client.startUpload(bucket, path, source.size, type)
      : await client.startCopy(bucket, path, source.size, type);
    cb.check();
    cb.checkpoint(upload.id);
  }
  const u = upload;
  if ((u.replace && !job.replace) || u.size !== source.size) throw new Error("Server did not reserve a new copy.");
  const multi = u.mode === "multipart";
  const count = multi ? u.partCount! : 1;
  const partSize = multi ? u.partSize! : source.size;
  if (!count || (multi && (!partSize || Math.ceil(source.size / partSize) !== count))) {
    throw new Error("Invalid upload size from server.");
  }
  let done = 0;
  const uploaded = new Map(u.uploaded?.map(p => [p.number, p.size]));
  for (let i = 1; i <= count; i++) {
    cb.check();
    const start = (i - 1) * partSize;
    const size = Math.min(partSize, source.size - start);
    if (uploaded.get(i) !== size) {
      const urlFor = (s: Upload) => multi ? s.parts?.find(p => p.number === i)?.url : s.url;
      let url = urlFor(u);
      for (let attempt = 0; attempt < 2; attempt++) {
        if (!url) url = urlFor(await client.sign(u.id, multi ? [i] : []));
        cb.check();
        if (!url) throw new Error("Server did not return an upload link.");
        const status = await cb.put(url, start, size, done);
        cb.check();
        if (status >= 200 && status < 300) break;
        if ((status === 403 || status === 0 || status >= 500) && !attempt) {
          url = undefined;
          continue;
        }
        throw new Error(status ? "Storage refused the upload (HTTP " + status + ")." : "Check your connection and access to the file.");
      }
    }
    done += size;
    cb.progress(done);
  }
  await validate();
  return client.complete(u.id);
}
