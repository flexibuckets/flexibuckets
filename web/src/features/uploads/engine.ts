import { ApiError } from "@/api/client";
import type { FileItem } from "@/api/files";
import type { StartUploadInput, Upload } from "@/api/uploads";
import { localPersist, type Persist } from "./persist";
import { UploadHttpError, type putWithProgress } from "./xhr";

export type UploadApi = {
  startUpload: (bucketId: string, input: StartUploadInput) => Promise<Upload>;
  signParts: (uploadId: string, parts?: number[]) => Promise<Upload>;
  getUpload: (uploadId: string) => Promise<Upload>;
  completeUpload: (uploadId: string) => Promise<FileItem>;
  abortUpload: (uploadId: string) => Promise<void>;
};

export type UploadStatus = "queued" | "uploading" | "paused" | "done" | "error" | "waiting-file";

export type UploadJob = {
  id: string;
  name: string;
  size: number;
  bucketId: string;
  folderId: string | null;
  status: UploadStatus;
  loaded: number;
  /** Bytes per second over the last 5 s. */
  speed: number;
  /** Seconds left, or null when unknown. */
  eta: number | null;
  error?: { code: string; message: string };
  fileId?: string;
  uploadId?: string;
};

export const CORS_MESSAGE = "This bucket doesn't allow uploads from this address.";

const MAX_FILES = 2;
const MAX_PARTS = 4;
const SIGN_BATCH = 100;
const BACKOFF_MS = [1000, 2000, 4000];
const SPEED_WINDOW_MS = 5000;

type Entry = {
  job: UploadJob;
  file?: File;
  lastModified: number;
  upload?: Upload;
  urls: Map<number, string>;
  /** Parts known to be in the bucket. */
  done: Set<number>;
  /** Bytes sent so far by parts in flight. */
  inflight: Map<number, number>;
  controllers: Set<AbortController>;
  samples: { t: number; loaded: number }[];
  signing?: Promise<void>;
  starting?: Promise<void>;
  completing?: Promise<FileItem>;
  /** Bumped by pause, cancel and failure so a stale run stops at its next step. */
  run: number;
  cancelled: boolean;
};

/** Thrown inside a run that was paused, cancelled or failed elsewhere; never surfaces. */
class Stopped extends Error {}

class JobError extends Error {
  code: string;
  constructor(code: string, message: string) {
    super(message);
    this.code = code;
  }
}

let seq = 0;

export class UploadEngine {
  private api: UploadApi;
  private put: typeof putWithProgress;
  private now: () => number;
  private persist: Persist;
  private entries: Entry[] = [];
  private listeners = new Set<() => void>();
  private snapshot: UploadJob[] = [];

  constructor(deps: { api: UploadApi; put: typeof putWithProgress; now?: () => number; persist?: Persist }) {
    this.api = deps.api;
    this.put = deps.put;
    this.now = deps.now ?? Date.now;
    this.persist = deps.persist ?? localPersist;
    for (const s of this.persist.listSaved()) {
      const e = this.entry({
        name: s.name,
        size: s.size,
        bucketId: s.bucketId,
        folderId: s.folderId,
        status: "waiting-file",
        uploadId: s.uploadId,
      });
      e.lastModified = s.lastModified;
      this.entries.push(e);
    }
    this.snapshot = this.entries.map((e) => ({ ...e.job }));
  }

  add(files: { file: File; bucketId: string; folderId: string | null }[]): string[] {
    const ids = files.map(({ file, bucketId, folderId }) => {
      const e = this.entry({ name: file.name, size: file.size, bucketId, folderId, status: "queued" });
      e.file = file;
      e.lastModified = file.lastModified;
      this.entries.push(e);
      return e.job.id;
    });
    this.pump();
    return ids;
  }

  pause(jobId: string): void {
    const e = this.find(jobId);
    if (!e || (e.job.status !== "uploading" && e.job.status !== "queued")) return;
    this.stop(e);
    e.job.status = "paused";
    this.pump();
  }

  resume(jobId: string): void {
    const e = this.find(jobId);
    if (!e || e.job.status !== "paused") return;
    e.job.status = "queued";
    this.pump();
  }

  retry(jobId: string): void {
    const e = this.find(jobId);
    if (!e || e.job.status !== "error") return;
    e.job.error = undefined;
    e.job.status = "queued";
    this.pump();
  }

  cancel(jobId: string): void {
    const e = this.find(jobId);
    if (!e) return;
    this.stop(e);
    e.cancelled = true;
    this.entries = this.entries.filter((x) => x !== e);
    const uploadId = e.job.uploadId;
    if (uploadId && e.job.status !== "done") {
      this.persist.removeSaved(uploadId);
      this.api.abortUpload(uploadId).catch(() => {});
    }
    this.pump();
  }

  /** Give a saved upload (from an earlier page load) its file back and resume it. */
  reattach(file: File): boolean {
    const e = this.entries.find(
      (x) =>
        x.job.status === "waiting-file" &&
        x.job.name === file.name &&
        x.job.size === file.size &&
        x.lastModified === file.lastModified,
    );
    if (!e) return false;
    e.file = file;
    e.job.status = "queued";
    this.pump();
    return true;
  }

  subscribe = (fn: () => void): (() => void) => {
    this.listeners.add(fn);
    return () => {
      this.listeners.delete(fn);
    };
  };

  getSnapshot = (): UploadJob[] => this.snapshot;

  // --- internals ---

  private entry(job: Omit<UploadJob, "id" | "loaded" | "speed" | "eta">): Entry {
    return {
      job: { id: `job-${++seq}`, loaded: 0, speed: 0, eta: null, ...job },
      lastModified: 0,
      urls: new Map(),
      done: new Set(),
      inflight: new Map(),
      controllers: new Set(),
      samples: [],
      run: 0,
      cancelled: false,
    };
  }

  private find(jobId: string): Entry | undefined {
    return this.entries.find((e) => e.job.id === jobId);
  }

  private emit(): void {
    this.snapshot = this.entries.map((e) => ({ ...e.job }));
    for (const fn of this.listeners) fn();
  }

  /** Start queued jobs while fewer than MAX_FILES are uploading. */
  private pump(): void {
    let active = this.entries.filter((e) => e.job.status === "uploading").length;
    for (const e of this.entries) {
      if (active >= MAX_FILES) break;
      if (e.job.status !== "queued" || !e.file) continue;
      e.job.status = "uploading";
      active++;
      void this.run(e);
    }
    this.emit();
  }

  /** Invalidate the current run and abort its PUTs; finished parts are kept. */
  private stop(e: Entry): void {
    e.run++;
    for (const c of e.controllers) c.abort();
    e.controllers.clear();
    e.inflight.clear();
    e.job.loaded = this.loadedOf(e);
    e.job.speed = 0;
    e.job.eta = null;
  }

  private async run(e: Entry): Promise<void> {
    const run = ++e.run;
    const check = () => {
      if (e.run !== run) throw new Stopped();
    };
    try {
      // A complete already sent (before a pause) decides the outcome; don't upload again.
      if (!e.completing) {
        await this.prepare(e, check);
        e.samples = [{ t: this.now(), loaded: this.loadedOf(e) }];
        await this.transfer(e, this.missing(e), check);
      }
      await this.finish(e, check);
    } catch (err) {
      if (e.run !== run) return;
      this.stop(e);
      e.job.status = "error";
      e.job.error = toJobError(err);
    } finally {
      if (e.run === run || e.job.status === "error") this.pump();
    }
  }

  /** Start a session, or find out what an existing one still needs. */
  private async prepare(e: Entry, check: () => void): Promise<void> {
    if (!e.upload && !e.job.uploadId) {
      // One start per job: a run resumed while the first start is pending waits for it.
      e.starting ??= this.start(e);
      await e.starting;
      check();
      return;
    }
    if (e.upload?.mode === "single") {
      // No partial state for a single PUT: sign again and send the whole file.
      e.done.clear();
      e.urls.clear();
      return;
    }
    let up: Upload;
    try {
      up = await this.api.getUpload(e.job.uploadId!);
    } catch (err) {
      check();
      if (err instanceof ApiError && err.code === "no_such_upload") {
        // The provider dropped the multipart upload: start over with a new one.
        this.forget(e);
        return this.prepare(e, check);
      }
      if (err instanceof ApiError && err.status === 404) {
        // Expired, aborted or already completed: uploading again could make a duplicate.
        this.forget(e);
        throw new JobError("not_found", "This upload is no longer available.");
      }
      throw err;
    }
    check();
    e.upload = up;
    e.urls.clear();
    e.done = new Set(up.mode === "multipart" ? (up.uploaded ?? []).map((p) => p.number) : []);
    e.job.loaded = this.loadedOf(e);
  }

  /** Start the job's session and attach it to the entry, whichever run is current when it arrives. */
  private async start(e: Entry): Promise<void> {
    const file = e.file!;
    const input: StartUploadInput = { name: file.name, size: file.size, folderId: e.job.folderId, onConflict: "rename" };
    if (file.type) input.type = file.type;
    let up: Upload;
    try {
      // Defer invocation so a synchronous throw cannot leave a rejected
      // starting promise attached after the catch clears it.
      up = await Promise.resolve().then(() => this.api.startUpload(e.job.bucketId, input));
    } catch (err) {
      e.starting = undefined;
      throw err;
    }
    if (e.cancelled) {
      this.api.abortUpload(up.id).catch(() => {});
      return;
    }
    e.upload = up;
    e.job.uploadId = up.id;
    e.done.clear();
    this.storeUrls(e, up);
    if (up.mode === "multipart") {
      this.persist.saveUpload({
        uploadId: up.id,
        bucketId: e.job.bucketId,
        folderId: e.job.folderId,
        name: file.name,
        size: file.size,
        lastModified: file.lastModified,
        startedAt: Date.now(),
      });
    }
    this.emit();
  }

  /** Drop the entry's session so the next start makes a new one. */
  private forget(e: Entry): void {
    this.persist.removeSaved(e.job.uploadId!);
    e.upload = undefined;
    e.job.uploadId = undefined;
    e.starting = undefined;
  }

  private missing(e: Entry): number[] {
    const count = this.partCount(e);
    const out: number[] = [];
    for (let n = 1; n <= count; n++) if (!e.done.has(n)) out.push(n);
    return out;
  }

  private partCount(e: Entry): number {
    return e.upload!.mode === "multipart" ? e.upload!.partCount! : 1;
  }

  private partBytes(e: Entry, n: number): number {
    if (e.upload!.mode !== "multipart") return e.job.size;
    const ps = e.upload!.partSize!;
    return Math.min(ps, e.job.size - (n - 1) * ps);
  }

  private loadedOf(e: Entry): number {
    if (!e.upload) return e.job.loaded;
    let sum = 0;
    for (const n of e.done) sum += this.partBytes(e, n);
    for (const v of e.inflight.values()) sum += v;
    return sum;
  }

  /** Upload the given parts, MAX_PARTS at a time. */
  private async transfer(e: Entry, parts: number[], check: () => void): Promise<void> {
    const queue = [...parts];
    const worker = async () => {
      for (let n = queue.shift(); n !== undefined; n = queue.shift()) await this.putPart(e, n, check);
    };
    await Promise.all(Array.from({ length: Math.min(MAX_PARTS, queue.length) }, worker));
  }

  private async putPart(e: Entry, n: number, check: () => void): Promise<void> {
    const up = e.upload!;
    const multipart = up.mode === "multipart";
    const start = (n - 1) * (up.partSize ?? 0);
    const body = multipart ? e.file!.slice(start, start + this.partBytes(e, n)) : e.file!;
    let resigned = false;
    let retries = 0;
    for (;;) {
      const url = await this.urlFor(e, n, check);
      const ctl = new AbortController();
      e.controllers.add(ctl);
      try {
        await this.put(url, body, {
          contentType: multipart ? undefined : up.type,
          signal: ctl.signal,
          onProgress: (loaded) => {
            if (ctl.signal.aborted) return;
            e.inflight.set(n, loaded);
            this.progress(e);
          },
        });
        check();
        e.inflight.delete(n);
        e.done.add(n);
        this.progress(e);
        return;
      } catch (err) {
        check();
        e.inflight.delete(n);
        if (!(err instanceof UploadHttpError)) throw err;
        if (err.code === "cors") throw new JobError("cors", CORS_MESSAGE);
        if (err.code === "expired" && !resigned) {
          resigned = true;
          e.urls.delete(n);
          this.storeUrls(e, await this.api.signParts(up.id, multipart ? [n] : undefined));
          check();
          continue;
        }
        if (err.code === "http" && retries < BACKOFF_MS.length) {
          await sleep(BACKOFF_MS[retries++]);
          check();
          continue;
        }
        throw new JobError(err.code, err.code === "expired" ? "The upload link expired." : err.message);
      } finally {
        e.controllers.delete(ctl);
      }
    }
  }

  /** The URL for part n, signing the next batch of up to SIGN_BATCH parts when needed. */
  private async urlFor(e: Entry, n: number, check: () => void): Promise<string> {
    while (!e.urls.has(n)) {
      if (!e.signing) {
        const up = e.upload!;
        let batch: number[] | undefined;
        if (up.mode === "multipart") {
          const rest = this.missing(e).filter((p) => p !== n && !e.urls.has(p) && p > n);
          batch = [n, ...rest].slice(0, SIGN_BATCH);
        }
        e.signing = this.api
          .signParts(up.id, batch)
          .then((signed) => this.storeUrls(e, signed))
          .finally(() => {
            e.signing = undefined;
          });
      }
      await e.signing;
      check();
    }
    return e.urls.get(n)!;
  }

  private storeUrls(e: Entry, up: Upload): void {
    if (up.url) e.urls.set(1, up.url);
    for (const p of up.parts ?? []) e.urls.set(p.number, p.url);
  }

  /** Complete; on upload_incomplete, send the missing parts once more and try again. */
  private async finish(e: Entry, check: () => void): Promise<void> {
    let retried = false;
    for (;;) {
      try {
        await this.complete(e);
        return;
      } catch (err) {
        check();
        if (!retried && err instanceof ApiError && err.status === 409 && err.code === "upload_incomplete") {
          retried = true;
          const listed = err.extra.missingParts;
          const missing = Array.isArray(listed) ? (listed as number[]) : [1];
          for (const n of missing) e.done.delete(n);
          await this.transfer(e, missing, check);
          continue;
        }
        throw err;
      }
    }
  }

  /**
   * The one in-flight complete call. Its success marks the job done even if the run that
   * sent it was paused meanwhile: the file exists, and a second complete would 404.
   */
  private complete(e: Entry): Promise<FileItem> {
    if (!e.completing) {
      const p = this.api.completeUpload(e.upload!.id);
      e.completing = p;
      p.then(
        (file) => this.landed(e, file),
        () => {},
      ).finally(() => {
        if (e.completing === p) e.completing = undefined;
      });
    }
    return e.completing;
  }

  private landed(e: Entry, file: FileItem): void {
    if (e.cancelled) return;
    e.job.status = "done";
    e.job.error = undefined;
    e.job.fileId = file.id;
    e.job.loaded = e.job.size;
    e.job.speed = 0;
    e.job.eta = null;
    this.persist.removeSaved(e.upload!.id);
    this.pump();
  }

  private progress(e: Entry): void {
    const loaded = this.loadedOf(e);
    const t = this.now();
    e.job.loaded = loaded;
    e.samples.push({ t, loaded });
    // Keep one sample at or before the window start as the anchor.
    while (e.samples.length > 2 && e.samples[1].t <= t - SPEED_WINDOW_MS) e.samples.shift();
    const first = e.samples[0];
    const dt = (t - first.t) / 1000;
    e.job.speed = dt > 0 ? Math.max(0, loaded - first.loaded) / dt : 0;
    e.job.eta = e.job.speed > 0 ? Math.ceil((e.job.size - loaded) / e.job.speed) : null;
    this.emit();
  }
}

function sleep(ms: number): Promise<void> {
  return new Promise((r) => setTimeout(r, ms));
}

function toJobError(err: unknown): { code: string; message: string } {
  if (err instanceof JobError) return { code: err.code, message: err.message };
  if (err instanceof ApiError) return { code: err.code ?? "http", message: err.message };
  return { code: "network", message: err instanceof Error ? err.message : "Upload failed" };
}
