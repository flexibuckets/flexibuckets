import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { ApiError } from "@/api/client";
import type { FileItem } from "@/api/files";
import type { StartUploadInput, Upload } from "@/api/uploads";
import { UploadEngine, type UploadApi } from "./engine";
import { listSaved, saveUpload } from "./persist";
import { putWithProgress, UploadHttpError } from "./xhr";

const MiB = 1024 * 1024;

function fakeFile(name: string, size: number, lastModified = 1, type = "application/octet-stream"): File {
  return {
    name,
    size,
    type,
    lastModified,
    slice: (start = 0, end = size) => ({ size: Math.min(end, size) - start }) as Blob,
  } as unknown as File;
}

type PutCall = {
  url: string;
  size: number;
  contentType?: string;
  signal?: AbortSignal;
  onProgress?: (loaded: number) => void;
  resolve: () => void;
  reject: (err: unknown) => void;
  aborted: boolean;
};

/** A presigned PUT stand-in: calls stay pending until the test settles them, unless `auto` decides. */
class FakePut {
  calls: PutCall[] = [];
  pending: PutCall[] = [];
  maxInFlight = 0;
  constructor(private auto?: (call: PutCall) => "ok" | Error | "hold") {}

  fn = (url: string, body: Blob, opts: { contentType?: string; signal?: AbortSignal; onProgress?: (n: number) => void }) =>
    new Promise<void>((resolve, reject) => {
      const call: PutCall = {
        url,
        size: body.size,
        contentType: opts.contentType,
        signal: opts.signal,
        onProgress: opts.onProgress,
        aborted: false,
        resolve: () => {
          this.pending = this.pending.filter((c) => c !== call);
          resolve();
        },
        reject: (err) => {
          this.pending = this.pending.filter((c) => c !== call);
          reject(err);
        },
      };
      opts.signal?.addEventListener("abort", () => {
        call.aborted = true;
        call.reject(new DOMException("Aborted", "AbortError"));
      });
      this.calls.push(call);
      this.pending.push(call);
      this.maxInFlight = Math.max(this.maxInFlight, this.pending.length);
      const decision = this.auto?.(call) ?? "hold";
      if (decision === "ok") queueMicrotask(call.resolve);
      else if (decision instanceof Error) queueMicrotask(() => call.reject(decision));
    });

  part(n: number): PutCall[] {
    return this.calls.filter((c) => partOf(c.url) === n);
  }
}

function partOf(url: string): number {
  const m = /\/part\/(\d+)/.exec(url);
  return m ? Number(m[1]) : 1;
}

function fakeApi(opts: { partSize?: number; type?: string } = {}) {
  const partSize = opts.partSize ?? 16 * MiB;
  let signs = 0;
  const sessions = new Map<string, Upload>();
  const base = (id: string, input: StartUploadInput): Upload => {
    const multipart = input.size > 32 * MiB;
    const partCount = Math.ceil(input.size / partSize);
    return {
      id,
      fileId: `file-${id}`,
      bucketId: "b1",
      folderId: input.folderId ?? null,
      name: input.name,
      key: `k/${input.name}`,
      size: input.size,
      type: opts.type ?? "text/plain",
      replace: false,
      mode: multipart ? "multipart" : "single",
      ...(multipart ? { partSize, partCount } : {}),
      urlExpiresAt: "",
      expiresAt: "",
    };
  };
  const partUrls = (parts: number[]) => parts.map((n) => ({ number: n, url: `https://s3/part/${n}?s=${++signs}` }));
  let nextId = 1;
  const api = {
    startUpload: vi.fn(async (_bucketId: string, input: StartUploadInput) => {
      const up = base(`up${nextId++}`, input);
      sessions.set(up.id, up);
      if (up.mode === "single") return { ...up, url: `https://s3/single/${up.id}` };
      const first = Array.from({ length: Math.min(up.partCount!, 100) }, (_, i) => i + 1);
      return { ...up, parts: partUrls(first) };
    }),
    signParts: vi.fn(async (id: string, parts?: number[]) => {
      const up = sessions.get(id)!;
      if (up.mode === "single") return { ...up, url: `https://s3/single/${id}?s=${++signs}` };
      return { ...up, parts: partUrls(parts ?? []) };
    }),
    getUpload: vi.fn(async (id: string): Promise<Upload> => ({ ...sessions.get(id)!, uploaded: [] })),
    completeUpload: vi.fn(async (id: string) => ({ id: sessions.get(id)!.fileId }) as FileItem),
    abortUpload: vi.fn(async (_id: string) => {}),
  };
  /** Register a session that exists only on the server (e.g. from a previous page load). */
  const seed = (id: string, input: StartUploadInput) => sessions.set(id, base(id, input));
  return { api, seed };
}

async function flush() {
  for (let i = 0; i < 50; i++) await Promise.resolve();
}

/** Settle every pending PUT until none is left. */
async function drain(put: FakePut) {
  await flush();
  while (put.pending.length) {
    for (const c of [...put.pending]) c.resolve();
    await flush();
  }
}

function engineWith(api: UploadApi, put: FakePut, now?: () => number) {
  return new UploadEngine({ api, put: put.fn as typeof putWithProgress, now });
}

beforeEach(() => {
  vi.useFakeTimers();
});
afterEach(() => {
  vi.useRealTimers();
});

describe("UploadEngine", () => {
  it("uploads a small file with one PUT and completes it", async () => {
    const { api } = fakeApi();
    const put = new FakePut();
    const engine = engineWith(api, put);
    const [id] = engine.add([{ file: fakeFile("a.txt", 1000), bucketId: "b1", folderId: null }]);
    await drain(put);

    expect(api.startUpload).toHaveBeenCalledWith(
      "b1",
      expect.objectContaining({ name: "a.txt", size: 1000, folderId: null, onConflict: "rename" }),
    );
    expect(put.calls).toHaveLength(1);
    expect(put.calls[0].url).toBe("https://s3/single/up1");
    expect(put.calls[0].size).toBe(1000);
    expect(put.calls[0].contentType).toBe("text/plain");
    expect(api.completeUpload).toHaveBeenCalledWith("up1");
    const job = engine.getSnapshot().find((j) => j.id === id)!;
    expect(job.status).toBe("done");
    expect(job.fileId).toBe("file-up1");
    expect(job.loaded).toBe(1000);
    expect(listSaved()).toEqual([]);
  });

  it("slices a 100 MiB file at partSize and runs at most 4 parts at once", async () => {
    const { api } = fakeApi({ partSize: 16 * MiB });
    const put = new FakePut();
    const engine = engineWith(api, put);
    engine.add([{ file: fakeFile("big.bin", 100 * MiB), bucketId: "b1", folderId: "f1" }]);
    await flush();
    expect(put.pending).toHaveLength(4);
    await drain(put);

    expect(put.calls.map((c) => c.size)).toEqual([...Array(6).fill(16 * MiB), 4 * MiB]);
    expect(put.calls.map((c) => partOf(c.url)).sort()).toEqual([1, 2, 3, 4, 5, 6, 7]);
    expect(put.maxInFlight).toBe(4);
    expect(put.calls.every((c) => c.contentType === undefined)).toBe(true);
    expect(api.signParts).not.toHaveBeenCalled();
    expect(api.completeUpload).toHaveBeenCalledTimes(1);
    expect(engine.getSnapshot()[0].status).toBe("done");
  });

  it("fetches part URLs past the first 100 in batches", async () => {
    const { api } = fakeApi({ partSize: 16 * MiB });
    const put = new FakePut(() => "ok");
    const engine = engineWith(api, put);
    engine.add([{ file: fakeFile("huge.bin", 250 * 16 * MiB), bucketId: "b1", folderId: null }]);
    for (let i = 0; i < 100 && engine.getSnapshot()[0].status === "uploading"; i++) await flush();

    expect(put.calls).toHaveLength(250);
    expect(api.signParts).toHaveBeenCalledTimes(2);
    expect(api.signParts.mock.calls[0][1]).toEqual(Array.from({ length: 100 }, (_, i) => i + 101));
    expect(api.signParts.mock.calls[1][1]).toEqual(Array.from({ length: 50 }, (_, i) => i + 201));
    expect(engine.getSnapshot()[0].status).toBe("done");
  });

  it("uploads at most 2 files at once; the third waits", async () => {
    const { api } = fakeApi();
    const put = new FakePut();
    const engine = engineWith(api, put);
    engine.add([
      { file: fakeFile("1.txt", 10), bucketId: "b1", folderId: null },
      { file: fakeFile("2.txt", 10), bucketId: "b1", folderId: null },
      { file: fakeFile("3.txt", 10), bucketId: "b1", folderId: null },
    ]);
    await flush();
    expect(engine.getSnapshot().map((j) => j.status)).toEqual(["uploading", "uploading", "queued"]);
    expect(put.pending).toHaveLength(2);
    expect(api.startUpload).toHaveBeenCalledTimes(2);

    put.pending[0].resolve();
    await flush();
    expect(engine.getSnapshot().map((j) => j.status)).toEqual(["done", "uploading", "uploading"]);
    await drain(put);
    expect(engine.getSnapshot().map((j) => j.status)).toEqual(["done", "done", "done"]);
  });

  it("retries a part that fails with http after 1 s and 2 s", async () => {
    const { api } = fakeApi();
    let fails = 0;
    const put = new FakePut((c) => (partOf(c.url) === 3 && fails++ < 2 ? new UploadHttpError(500, "http") : "ok"));
    const engine = engineWith(api, put);
    engine.add([{ file: fakeFile("big.bin", 100 * MiB), bucketId: "b1", folderId: null }]);
    await flush();
    expect(put.part(3)).toHaveLength(1);

    await vi.advanceTimersByTimeAsync(999);
    expect(put.part(3)).toHaveLength(1);
    await vi.advanceTimersByTimeAsync(1);
    await flush();
    expect(put.part(3)).toHaveLength(2);

    await vi.advanceTimersByTimeAsync(1999);
    expect(put.part(3)).toHaveLength(2);
    await vi.advanceTimersByTimeAsync(1);
    await flush();
    expect(put.part(3)).toHaveLength(3);
    await flush();

    expect(engine.getSnapshot()[0].status).toBe("done");
    expect(api.completeUpload).toHaveBeenCalledTimes(1);
  });

  it("gives up after 3 http retries", async () => {
    const { api } = fakeApi();
    const put = new FakePut((c) => (partOf(c.url) === 2 ? new UploadHttpError(503, "http") : "ok"));
    const engine = engineWith(api, put);
    engine.add([{ file: fakeFile("big.bin", 100 * MiB), bucketId: "b1", folderId: null }]);
    await vi.advanceTimersByTimeAsync(1000 + 2000 + 4000);
    await flush();

    expect(put.part(2)).toHaveLength(4);
    const job = engine.getSnapshot()[0];
    expect(job.status).toBe("error");
    expect(job.error?.code).toBe("http");
    expect(api.completeUpload).not.toHaveBeenCalled();
  });

  it("stops at once on a cors failure, without retries", async () => {
    const { api } = fakeApi();
    const put = new FakePut((c) => (partOf(c.url) === 1 ? new UploadHttpError(0, "cors") : "hold"));
    const engine = engineWith(api, put);
    engine.add([{ file: fakeFile("big.bin", 100 * MiB), bucketId: "b1", folderId: null }]);
    await flush();
    await vi.advanceTimersByTimeAsync(10_000);

    const job = engine.getSnapshot()[0];
    expect(job.status).toBe("error");
    expect(job.error).toEqual({ code: "cors", message: "This bucket doesn't allow uploads from this address." });
    expect(put.part(1)).toHaveLength(1);
    expect(put.calls.filter((c) => partOf(c.url) !== 1).every((c) => c.aborted)).toBe(true);
    expect(put.pending).toHaveLength(0);
    expect(api.completeUpload).not.toHaveBeenCalled();
  });

  it("re-signs a part once when its URL expired", async () => {
    const { api } = fakeApi();
    let expired = false;
    const put = new FakePut((c) => {
      if (partOf(c.url) === 2 && !expired) {
        expired = true;
        return new UploadHttpError(403, "expired");
      }
      return "ok";
    });
    const engine = engineWith(api, put);
    engine.add([{ file: fakeFile("big.bin", 100 * MiB), bucketId: "b1", folderId: null }]);
    await drain(put);
    await flush();

    expect(api.signParts).toHaveBeenCalledTimes(1);
    expect(api.signParts).toHaveBeenCalledWith("up1", [2]);
    expect(put.part(2)).toHaveLength(2);
    expect(put.part(2)[1].url).not.toBe(put.part(2)[0].url);
    expect(engine.getSnapshot()[0].status).toBe("done");
  });

  it("pauses in-flight parts and resumes only the missing ones", async () => {
    const { api } = fakeApi();
    const put = new FakePut();
    const engine = engineWith(api, put);
    const [id] = engine.add([{ file: fakeFile("big.bin", 100 * MiB), bucketId: "b1", folderId: null }]);
    await flush();
    for (const n of [1, 2, 3]) put.part(n)[0].resolve();
    await flush();
    expect(put.pending.map((c) => partOf(c.url)).sort()).toEqual([4, 5, 6, 7]);

    engine.pause(id);
    await flush();
    let job = engine.getSnapshot()[0];
    expect(job.status).toBe("paused");
    expect(job.loaded).toBe(3 * 16 * MiB);
    expect(job.speed).toBe(0);
    expect(job.eta).toBeNull();
    expect(put.pending).toHaveLength(0);
    expect(put.calls.filter((c) => partOf(c.url) >= 4).every((c) => c.aborted)).toBe(true);

    api.getUpload.mockImplementationOnce(async () => ({
      ...(await api.startUpload.mock.results[0].value),
      uploaded: [1, 2, 3, 4].map((n) => ({ number: n, etag: `e${n}`, size: 16 * MiB })),
    }));
    const before = put.calls.length;
    engine.resume(id);
    await drain(put);

    expect(api.getUpload).toHaveBeenCalledWith("up1");
    expect(api.signParts).toHaveBeenCalledWith("up1", [5, 6, 7]);
    expect(put.calls.slice(before).map((c) => partOf(c.url)).sort()).toEqual([5, 6, 7]);
    expect(api.startUpload).toHaveBeenCalledTimes(1);
    job = engine.getSnapshot()[0];
    expect(job.status).toBe("done");
  });

  it("re-signs and PUTs a single upload again on resume", async () => {
    const { api } = fakeApi();
    const put = new FakePut();
    const engine = engineWith(api, put);
    const [id] = engine.add([{ file: fakeFile("a.txt", 1000), bucketId: "b1", folderId: null }]);
    await flush();
    engine.pause(id);
    await flush();
    engine.resume(id);
    await drain(put);

    expect(api.signParts).toHaveBeenCalledWith("up1", undefined);
    expect(put.calls).toHaveLength(2);
    expect(put.calls[1].size).toBe(1000);
    expect(engine.getSnapshot()[0].status).toBe("done");
  });

  it("reattaches a saved upload only to the same file", async () => {
    const { api, seed } = fakeApi();
    seed("up9", { name: "big.bin", size: 100 * MiB, folderId: "f1" });
    saveUpload({
      uploadId: "up9",
      bucketId: "b1",
      folderId: "f1",
      name: "big.bin",
      size: 100 * MiB,
      lastModified: 111,
      startedAt: Date.now(),
    });
    api.getUpload.mockImplementation(async (uid: string) => ({
      id: uid,
      fileId: "file-up9",
      bucketId: "b1",
      folderId: "f1",
      name: "big.bin",
      key: "k",
      size: 100 * MiB,
      type: "application/octet-stream",
      replace: false,
      mode: "multipart",
      partSize: 16 * MiB,
      partCount: 7,
      uploaded: [1, 2, 3, 4, 5].map((n) => ({ number: n, etag: "e", size: 16 * MiB })),
      urlExpiresAt: "",
      expiresAt: "",
    }));
    const put = new FakePut(() => "ok");
    const engine = engineWith(api, put);
    let job = engine.getSnapshot()[0];
    expect(job).toMatchObject({ status: "waiting-file", name: "big.bin", uploadId: "up9", bucketId: "b1", folderId: "f1" });

    expect(engine.reattach(fakeFile("big.bin", 100 * MiB, 222))).toBe(false);
    expect(engine.getSnapshot()[0].status).toBe("waiting-file");

    expect(engine.reattach(fakeFile("big.bin", 100 * MiB, 111))).toBe(true);
    await drain(put);
    await flush();

    expect(api.getUpload).toHaveBeenCalledWith("up9");
    expect(api.startUpload).not.toHaveBeenCalled();
    expect(put.calls.map((c) => partOf(c.url)).sort()).toEqual([6, 7]);
    expect(api.completeUpload).toHaveBeenCalledWith("up9");
    job = engine.getSnapshot()[0];
    expect(job.status).toBe("done");
    expect(listSaved()).toEqual([]);
  });

  it("re-uploads missingParts once when complete says upload_incomplete", async () => {
    const { api } = fakeApi();
    api.completeUpload.mockRejectedValueOnce(
      new ApiError(409, "Upload is incomplete", "upload_incomplete", { missingParts: [2] }),
    );
    const put = new FakePut(() => "ok");
    const engine = engineWith(api, put);
    engine.add([{ file: fakeFile("big.bin", 100 * MiB), bucketId: "b1", folderId: null }]);
    await drain(put);
    await flush();

    expect(put.calls).toHaveLength(8);
    expect(put.part(2)).toHaveLength(2);
    expect(api.completeUpload).toHaveBeenCalledTimes(2);
    expect(engine.getSnapshot()[0].status).toBe("done");
  });

  it("errors when complete is still incomplete after the re-upload", async () => {
    const { api } = fakeApi();
    api.completeUpload.mockRejectedValue(
      new ApiError(409, "Upload is incomplete", "upload_incomplete", { missingParts: [2] }),
    );
    const put = new FakePut(() => "ok");
    const engine = engineWith(api, put);
    engine.add([{ file: fakeFile("big.bin", 100 * MiB), bucketId: "b1", folderId: null }]);
    await drain(put);
    await flush();

    expect(put.part(2)).toHaveLength(2);
    expect(api.completeUpload).toHaveBeenCalledTimes(2);
    const job = engine.getSnapshot()[0];
    expect(job.status).toBe("error");
    expect(job.error?.code).toBe("upload_incomplete");
  });

  it("persists multipart uploads; cancel aborts the upload and forgets it", async () => {
    const { api } = fakeApi();
    const put = new FakePut();
    const engine = engineWith(api, put);
    const [id] = engine.add([{ file: fakeFile("big.bin", 100 * MiB, 77), bucketId: "b1", folderId: "f1" }]);
    await flush();
    expect(listSaved()).toEqual([
      expect.objectContaining({ uploadId: "up1", bucketId: "b1", folderId: "f1", name: "big.bin", size: 100 * MiB, lastModified: 77 }),
    ]);

    engine.cancel(id);
    await flush();
    expect(api.abortUpload).toHaveBeenCalledWith("up1");
    expect(listSaved()).toEqual([]);
    expect(engine.getSnapshot()).toEqual([]);
    expect(put.pending).toHaveLength(0);
  });

  it("does not persist single uploads", async () => {
    const { api } = fakeApi();
    const put = new FakePut();
    const engine = engineWith(api, put);
    engine.add([{ file: fakeFile("a.txt", 1000), bucketId: "b1", folderId: null }]);
    await flush();
    expect(put.pending).toHaveLength(1);
    expect(listSaved()).toEqual([]);
  });

  it("retry resumes a failed upload", async () => {
    const { api } = fakeApi();
    let cors = true;
    const put = new FakePut(() => (cors ? new UploadHttpError(0, "cors") : "ok"));
    const engine = engineWith(api, put);
    const [id] = engine.add([{ file: fakeFile("a.txt", 1000), bucketId: "b1", folderId: null }]);
    await flush();
    expect(engine.getSnapshot()[0].status).toBe("error");

    cors = false;
    engine.retry(id);
    await drain(put);
    const job = engine.getSnapshot()[0];
    expect(job.status).toBe("done");
    expect(job.error).toBeUndefined();
    expect(api.startUpload).toHaveBeenCalledTimes(1);
  });

  it("can retry when starting an upload throws synchronously", async () => {
    const { api } = fakeApi();
    api.startUpload.mockImplementationOnce(() => { throw new Error("offline"); });
    const put = new FakePut(() => "ok");
    const engine = engineWith(api, put);
    const [id] = engine.add([{ file: fakeFile("a.txt", 1000), bucketId: "b1", folderId: null }]);
    await flush();
    expect(engine.getSnapshot()[0].status).toBe("error");
    engine.retry(id);
    await drain(put);
    expect(engine.getSnapshot()[0].status).toBe("done");
    expect(api.startUpload).toHaveBeenCalledTimes(2);
  });

  it("computes speed and eta from the clock over a 5 s window", async () => {
    const { api } = fakeApi();
    const put = new FakePut();
    let t = 0;
    const engine = engineWith(api, put, () => t);
    engine.add([{ file: fakeFile("a.txt", 10 * MiB), bucketId: "b1", folderId: null }]);
    await flush();
    const call = put.pending[0];

    t = 2000;
    call.onProgress!(2 * MiB);
    let job = engine.getSnapshot()[0];
    expect(job.loaded).toBe(2 * MiB);
    expect(job.speed).toBe(MiB);
    expect(job.eta).toBe(8);

    t = 4000;
    call.onProgress!(4 * MiB);
    t = 10_000;
    call.onProgress!(7 * MiB);
    job = engine.getSnapshot()[0];
    // Samples at 0 and 2 s fall out of the window; the speed runs from 4 s to 10 s.
    expect(job.speed).toBe((3 * MiB) / 6);
    expect(job.eta).toBe(6);

    call.resolve();
    await flush();
    job = engine.getSnapshot()[0];
    expect(job.status).toBe("done");
    expect(job.eta).toBeNull();
  });

  it("notifies subscribers and keeps the snapshot stable between changes", async () => {
    const { api } = fakeApi();
    const put = new FakePut();
    const engine = engineWith(api, put);
    const fn = vi.fn();
    const off = engine.subscribe(fn);
    engine.add([{ file: fakeFile("a.txt", 10), bucketId: "b1", folderId: null }]);
    expect(fn).toHaveBeenCalled();
    expect(engine.getSnapshot()).toBe(engine.getSnapshot());
    off();
    fn.mockClear();
    await drain(put);
    expect(fn).not.toHaveBeenCalled();
  });
});

function deferred<T>() {
  let resolve!: (v: T) => void;
  let reject!: (e: unknown) => void;
  const promise = new Promise<T>((res, rej) => {
    resolve = res;
    reject = rej;
  });
  return { promise, resolve, reject };
}

describe("UploadEngine races (fix round 1)", () => {
  /** startUpload calls stay pending until the test releases them. */
  function heldStarts(api: ReturnType<typeof fakeApi>["api"]) {
    const real = api.startUpload.getMockImplementation()!;
    const held: { release: () => Promise<void> }[] = [];
    api.startUpload.mockImplementation((bucketId: string, input: StartUploadInput) => {
      const d = deferred<Awaited<ReturnType<typeof real>>>();
      const result = real(bucketId, input); // allocates the session id now, in call order
      held.push({
        release: async () => {
          d.resolve(await result);
          await flush();
        },
      });
      return d.promise;
    });
    return held;
  }

  it("pause and resume during startUpload reuse the one pending session", async () => {
    const { api } = fakeApi();
    const held = heldStarts(api);
    const put = new FakePut(() => "ok");
    const engine = engineWith(api, put);
    const [id] = engine.add([{ file: fakeFile("big.bin", 100 * MiB), bucketId: "b1", folderId: null }]);
    await flush();
    engine.pause(id);
    engine.resume(id);
    engine.pause(id);
    engine.resume(id);
    await flush();
    expect(held).toHaveLength(1);

    await held[0].release();
    await drain(put);
    await flush();

    expect(api.startUpload).toHaveBeenCalledTimes(1);
    expect(api.abortUpload).not.toHaveBeenCalled();
    expect(api.getUpload).not.toHaveBeenCalled();
    expect(api.completeUpload).toHaveBeenCalledTimes(1);
    expect(api.completeUpload).toHaveBeenCalledWith("up1");
    expect(put.calls).toHaveLength(7);
    expect(engine.getSnapshot()[0]).toMatchObject({ status: "done", uploadId: "up1" });
    expect(listSaved()).toEqual([]);
  });

  it("a session that arrives after a pause is kept and used on resume", async () => {
    const { api } = fakeApi();
    const held = heldStarts(api);
    const put = new FakePut(() => "ok");
    const engine = engineWith(api, put);
    const [id] = engine.add([{ file: fakeFile("big.bin", 100 * MiB), bucketId: "b1", folderId: null }]);
    await flush();
    engine.pause(id);
    await held[0].release();

    expect(engine.getSnapshot()[0]).toMatchObject({ status: "paused", uploadId: "up1" });
    expect(listSaved().map((s) => s.uploadId)).toEqual(["up1"]);
    expect(put.calls).toHaveLength(0);

    engine.resume(id);
    await drain(put);
    await flush();
    expect(api.startUpload).toHaveBeenCalledTimes(1);
    expect(api.abortUpload).not.toHaveBeenCalled();
    expect(api.completeUpload).toHaveBeenCalledWith("up1");
    expect(engine.getSnapshot()[0].status).toBe("done");
  });

  it("a pause during completeUpload does not discard a successful complete", async () => {
    const { api } = fakeApi();
    const d = deferred<FileItem>();
    api.completeUpload.mockReturnValueOnce(d.promise);
    const put = new FakePut(() => "ok");
    const engine = engineWith(api, put);
    const [id] = engine.add([{ file: fakeFile("big.bin", 100 * MiB), bucketId: "b1", folderId: null }]);
    await drain(put);
    await flush();
    expect(api.completeUpload).toHaveBeenCalledTimes(1);

    engine.pause(id);
    await flush();
    d.resolve({ id: "file-up1" } as FileItem);
    await flush();

    const job = engine.getSnapshot()[0];
    expect(job).toMatchObject({ status: "done", fileId: "file-up1", loaded: 100 * MiB });
    expect(listSaved()).toEqual([]);
    engine.resume(id);
    await flush();
    expect(api.getUpload).not.toHaveBeenCalled();
    expect(api.startUpload).toHaveBeenCalledTimes(1);
    expect(put.calls).toHaveLength(7);
  });

  it("resume while completeUpload is still pending waits for that complete", async () => {
    const { api } = fakeApi();
    const d = deferred<FileItem>();
    api.completeUpload.mockReturnValueOnce(d.promise);
    const put = new FakePut(() => "ok");
    const engine = engineWith(api, put);
    const [id] = engine.add([{ file: fakeFile("big.bin", 100 * MiB), bucketId: "b1", folderId: null }]);
    await drain(put);
    await flush();
    engine.pause(id);
    engine.resume(id);
    await flush();
    d.resolve({ id: "file-up1" } as FileItem);
    await flush();

    expect(api.completeUpload).toHaveBeenCalledTimes(1);
    expect(api.getUpload).not.toHaveBeenCalled();
    expect(api.startUpload).toHaveBeenCalledTimes(1);
    expect(put.calls).toHaveLength(7);
    expect(engine.getSnapshot()[0]).toMatchObject({ status: "done", fileId: "file-up1" });
  });

  it("a 404 from getUpload on resume errors instead of uploading a duplicate", async () => {
    const { api } = fakeApi();
    const put = new FakePut();
    const engine = engineWith(api, put);
    const [id] = engine.add([{ file: fakeFile("big.bin", 100 * MiB), bucketId: "b1", folderId: null }]);
    await flush();
    engine.pause(id);
    await flush();
    api.getUpload.mockRejectedValueOnce(new ApiError(404, "Not found", "not_found"));
    engine.resume(id);
    await flush();

    expect(api.startUpload).toHaveBeenCalledTimes(1);
    const job = engine.getSnapshot()[0];
    expect(job.status).toBe("error");
    expect(job.error).toEqual({ code: "not_found", message: "This upload is no longer available." });
    expect(put.pending).toHaveLength(0);
  });

  it("starts a new session when the provider dropped the multipart upload", async () => {
    const { api } = fakeApi();
    const put = new FakePut();
    const engine = engineWith(api, put);
    const [id] = engine.add([{ file: fakeFile("big.bin", 100 * MiB), bucketId: "b1", folderId: null }]);
    await flush();
    engine.pause(id);
    await flush();
    api.getUpload.mockRejectedValueOnce(new ApiError(502, "Upload not found", "no_such_upload"));
    engine.resume(id);
    await drain(put);
    await flush();

    expect(api.startUpload).toHaveBeenCalledTimes(2);
    expect(api.completeUpload).toHaveBeenCalledWith("up2");
    expect(engine.getSnapshot()[0]).toMatchObject({ status: "done", uploadId: "up2" });
    expect(listSaved()).toEqual([]);
  });

  it("cancel during startUpload aborts the session once it arrives", async () => {
    const { api } = fakeApi();
    const held = heldStarts(api);
    const put = new FakePut(() => "ok");
    const engine = engineWith(api, put);
    const [id] = engine.add([{ file: fakeFile("big.bin", 100 * MiB), bucketId: "b1", folderId: null }]);
    await flush();
    engine.cancel(id);
    await held[0].release();

    expect(api.abortUpload).toHaveBeenCalledWith("up1");
    expect(put.calls).toHaveLength(0);
    expect(listSaved()).toEqual([]);
    expect(engine.getSnapshot()).toEqual([]);
  });
});

describe("persist", () => {
  it("drops entries older than 7 days on read", () => {
    vi.setSystemTime(new Date("2026-12-16T00:00:00Z"));
    const day = 24 * 60 * 60 * 1000;
    const entry = { bucketId: "b1", folderId: null, name: "x", size: 1, lastModified: 1 };
    saveUpload({ ...entry, uploadId: "old", startedAt: Date.now() - 7 * day - 1 });
    saveUpload({ ...entry, uploadId: "new", startedAt: Date.now() - 6 * day });
    expect(listSaved().map((s) => s.uploadId)).toEqual(["new"]);
    expect(JSON.parse(localStorage.getItem("fb-uploads")!)).toHaveLength(1);
  });

  it("survives a corrupt store", () => {
    localStorage.setItem("fb-uploads", "{not json");
    expect(listSaved()).toEqual([]);
  });
});

describe("putWithProgress", () => {
  class FakeXHR {
    static last: FakeXHR;
    method = "";
    url = "";
    headers: Record<string, string> = {};
    withCredentials = false;
    status = 0;
    responseText = "";
    body: unknown;
    upload: { onprogress: ((e: { loaded: number }) => void) | null } = { onprogress: null };
    onload: (() => void) | null = null;
    onerror: (() => void) | null = null;
    onabort: (() => void) | null = null;
    aborted = false;
    constructor() {
      FakeXHR.last = this;
    }
    open(method: string, url: string) {
      this.method = method;
      this.url = url;
    }
    setRequestHeader(k: string, v: string) {
      this.headers[k] = v;
    }
    send(body: unknown) {
      this.body = body;
    }
    abort() {
      this.aborted = true;
      this.onabort?.();
    }
    finish(status: number, text = "") {
      this.status = status;
      this.responseText = text;
      if (status === 0) this.onerror?.();
      else this.onload?.();
    }
  }

  beforeEach(() => {
    vi.stubGlobal("XMLHttpRequest", FakeXHR);
  });
  afterEach(() => {
    vi.unstubAllGlobals();
  });

  it("PUTs the body with the content type and reports progress, without credentials", async () => {
    const onProgress = vi.fn();
    const body = new Blob(["hi"]);
    const p = putWithProgress("https://s3/x", body, { contentType: "text/plain", onProgress });
    const xhr = FakeXHR.last;
    expect(xhr.method).toBe("PUT");
    expect(xhr.url).toBe("https://s3/x");
    expect(xhr.headers["Content-Type"]).toBe("text/plain");
    expect(xhr.withCredentials).toBe(false);
    expect(xhr.body).toBe(body);
    xhr.upload.onprogress!({ loaded: 1 });
    expect(onProgress).toHaveBeenCalledWith(1);
    xhr.finish(200);
    await expect(p).resolves.toBeUndefined();
  });

  it.each([
    [0, "", "cors"],
    [403, "<Error><Code>AccessDenied</Code><Message>Request has expired</Message></Error>", "expired"],
    [403, "<Error><Code>SignatureDoesNotMatch</Code></Error>", "http"],
    [500, "", "http"],
  ])("maps status %i to %s", async (status, text, code) => {
    const p = putWithProgress("https://s3/x", new Blob(["hi"]), {});
    FakeXHR.last.finish(status, text);
    await expect(p).rejects.toMatchObject({ status, code });
    await expect(p).rejects.toBeInstanceOf(UploadHttpError);
  });

  it("aborts the request when the signal fires", async () => {
    const ctl = new AbortController();
    const p = putWithProgress("https://s3/x", new Blob(["hi"]), { signal: ctl.signal });
    ctl.abort();
    expect(FakeXHR.last.aborted).toBe(true);
    await expect(p).rejects.toMatchObject({ name: "AbortError" });
  });
});
