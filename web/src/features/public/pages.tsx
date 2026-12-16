import { useQuery } from "@tanstack/react-query";
import { useState } from "react";

import { api, ApiError } from "@/api/client";
import type { Upload } from "@/api/uploads";
import { Button } from "@/components/ui/button";
import { Logo } from "@/components/ui/logo";
import { putWithProgress } from "@/features/uploads/xhr";
import { formatBytes, formatDuration } from "@/lib/format";

type PublicFile = { id: string; name: string; size: number; type: string };
type PublicFolder = { id: string; name: string; items: number };
type Share = { kind: "file" | "folder"; name: string; sharedBy: string; file?: PublicFile; folder?: PublicFolder };
type Listing = { folder: PublicFolder; path: PublicFolder[]; folders: PublicFolder[]; files: PublicFile[]; next: string };
type UploadLink = { folder: string; owner: string; maxFileSize: number; filesLeft: number | null; allowedTypes: string[] };

const publicApi = <T,>(path: string, method = "GET", body?: unknown) =>
  api<T>(`/public/${path}`, { method, body }, { skipUnauthorized: true });

function PublicLayout({ children }: { children: React.ReactNode }) {
  return (
    <main className="min-h-screen bg-bg px-4 py-8 text-fg">
      <div className="mx-auto max-w-3xl">
        <a href="/" className="mb-8 inline-flex"><Logo /></a>
        <section className="rounded-card border border-line bg-card p-5 shadow-card sm:p-8">{children}</section>
      </div>
    </main>
  );
}

function Failure({ error }: { error: unknown }) {
  return <p role="alert" className="text-fg2">{error instanceof ApiError ? error.message : "Can't open this link. Check your connection and try again."}</p>;
}

export function PublicSharePage({ token }: { token: string }) {
  const base = `shares/${encodeURIComponent(token)}`;
  const [folder, setFolder] = useState<string>();
  const [cursor, setCursor] = useState("");
  const share = useQuery({ queryKey: ["public-share", token], queryFn: () => publicApi<{ share: Share }>(base) });
  const listing = useQuery({
    queryKey: ["public-listing", token, folder, cursor],
    enabled: share.data?.share.kind === "folder",
    queryFn: () => {
      const q = new URLSearchParams();
      if (folder) q.set("folderId", folder);
      if (cursor) q.set("cursor", cursor);
      return publicApi<Listing>(`${base}/items?${q}`);
    },
  });
  const download = (id?: string) => `/api/v2/public/${base}/download?redirect=1${id ? `&fileId=${encodeURIComponent(id)}` : ""}`;
  const zip = `/api/v2/public/${base}/zip${folder ? `?folderId=${encodeURIComponent(folder)}` : ""}`;
  const openFolder = (id?: string) => { setFolder(id); setCursor(""); };
  return (
    <PublicLayout>
      {share.isPending ? <p>Opening link…</p> : share.isError ? <Failure error={share.error} /> : <>
        <h1 className="font-serif text-3xl">{share.data.share.name}</h1>
        <p className="my-3 text-sm text-muted">Shared by {share.data.share.sharedBy}</p>
        {share.data.share.kind === "file" ? <a className="inline-block rounded-ctl bg-accent px-4 py-2 text-on-accent" href={download()}>Download file</a> : <>
          <a className="inline-block rounded-ctl bg-accent px-4 py-2 text-on-accent" href={zip}>Download as zip</a>
          {listing.isPending ? <p className="mt-4">Loading folder…</p> : listing.isError ? <Failure error={listing.error} /> : <>
            <nav aria-label="Shared folder path" className="my-4 flex flex-wrap gap-2 text-sm">
              {listing.data.path.map((p) => <button key={p.id} className="text-accent underline" onClick={() => openFolder(p.id)}>{p.name}</button>)}
            </nav>
            <ul className="divide-y divide-line">
              {listing.data.folders.map((f) => <li key={f.id} className="py-2"><button className="text-accent underline" onClick={() => openFolder(f.id)}>{f.name}/</button></li>)}
              {listing.data.files.map((f) => <li key={f.id} className="flex justify-between gap-4 py-2"><span>{f.name} <small className="text-muted">{formatBytes(f.size)}</small></span><a className="text-accent underline" href={download(f.id)}>Download</a></li>)}
            </ul>
            {!listing.data.folders.length && !listing.data.files.length && <p>This folder is empty.</p>}
            {listing.data.next && <Button className="mt-4" variant="secondary" onClick={() => setCursor(listing.data.next)}>Next page</Button>}
          </>}
        </>}
      </>}
    </PublicLayout>
  );
}

/** Upload directly to the signed S3 URLs, then ask the server to record the file. */
export async function uploadPublicFile(token: string, file: File, progress: (loaded: number) => void) {
  const base = `upload-links/${encodeURIComponent(token)}/uploads`;
  const { upload } = await publicApi<{ upload: Upload }>(base, "POST", { name: file.name, size: file.size, type: file.type || "application/octet-stream" });
  const target = `${base}/${encodeURIComponent(upload.id)}`;
  try {
    if (upload.mode === "single" && upload.url) {
      await putWithProgress(upload.url, file, { contentType: file.type || "application/octet-stream", onProgress: (n) => progress(Math.min(file.size, n)) });
    } else if (upload.mode === "multipart" && upload.partSize && upload.partCount) {
      const urls = new Map((upload.parts ?? []).map((p) => [p.number, p.url]));
      let sent = 0;
      for (let n = 1; n <= upload.partCount; n++) {
        if (!urls.has(n)) {
          const signed = await publicApi<{ upload: Upload }>(`${target}/sign`, "POST", { parts: [n] });
          for (const part of signed.upload.parts ?? []) urls.set(part.number, part.url);
        }
        const url = urls.get(n);
        if (!url) throw new Error("The server did not provide an upload URL.");
        const part = file.slice((n - 1) * upload.partSize, n * upload.partSize);
        await putWithProgress(url, part, { onProgress: (bytes) => progress(Math.min(file.size, sent + Math.min(bytes, part.size))) });
        sent += part.size;
      }
    } else throw new Error("The server did not provide an upload URL.");
    await publicApi(`${target}/complete`, "POST");
    progress(file.size);
  } catch (error) {
    try { await publicApi(target, "DELETE"); } catch { /* The server expires abandoned uploads. */ }
    throw error;
  }
}

const SPEED_WINDOW_MS = 5000;

/** Moving-average speed over the last few seconds, from (time, bytes) samples. */
class SpeedMeter {
  private samples: { t: number; bytes: number }[] = [];
  add(bytes: number, now = Date.now()) {
    this.samples.push({ t: now, bytes });
    while (this.samples.length > 2 && now - this.samples[1].t >= SPEED_WINDOW_MS) this.samples.shift();
  }
  /** Bytes per second, 0 when there is not enough data. */
  speed(): number {
    const first = this.samples[0];
    const last = this.samples[this.samples.length - 1];
    if (!first || last.t <= first.t) return 0;
    return Math.max(0, last.bytes - first.bytes) * 1000 / (last.t - first.t);
  }
}

type RowState = { name: string; size: number; status: "waiting" | "uploading" | "done" | "failed"; loaded: number; speed: number; error?: string };

function rowText(r: RowState): string {
  const pct = r.size > 0 ? Math.min(100, Math.floor(r.loaded * 100 / r.size)) : 0;
  if (r.status === "waiting") return "Waiting";
  if (r.status === "done") return "Uploaded";
  if (r.status === "failed") return `Couldn't upload: ${r.error}`;
  return r.speed > 0 ? `${pct}% · ${formatBytes(r.speed)}/s · ${formatDuration(Math.ceil((r.size - r.loaded) / r.speed))} left` : `${pct}%`;
}

function Bar({ label, value }: { label: string; value: number }) {
  return <div role="progressbar" aria-label={label} aria-valuenow={Math.round(value)} aria-valuemin={0} aria-valuemax={100} className="h-1 overflow-hidden rounded-full bg-line">
    <div className="h-full rounded-full bg-accent transition-[width]" style={{ width: `${value}%` }} />
  </div>;
}

function summaryText(rows: RowState[], speed: number, busy: boolean): string {
  const total = rows.reduce((n, r) => n + r.size, 0);
  const sent = rows.reduce((n, r) => n + (r.status === "done" ? r.size : r.loaded), 0);
  const done = rows.filter((r) => r.status === "done").length;
  if (!busy) return done === rows.length ? `${done} ${done === 1 ? "file" : "files"} uploaded` : `${done} of ${rows.length} ${rows.length === 1 ? "file" : "files"} uploaded`;
  const current = Math.min(rows.length, rows.findIndex((r) => r.status === "waiting") === -1 ? rows.length : rows.findIndex((r) => r.status === "waiting"));
  const eta = speed > 0 ? ` · ${formatDuration(Math.ceil((total - sent) / speed))} left` : "";
  return `Uploading ${current} of ${rows.length} ${rows.length === 1 ? "file" : "files"} · ${formatBytes(sent)} of ${formatBytes(total)}${eta}`;
}

export function PublicUploadPage({ token }: { token: string }) {
  const link = useQuery({ queryKey: ["public-upload", token], queryFn: () => publicApi<{ uploadLink: UploadLink }>(`upload-links/${encodeURIComponent(token)}`), retry: false });
  const [busy, setBusy] = useState(false);
  const [rows, setRows] = useState<RowState[]>([]);
  const [overallSpeed, setOverallSpeed] = useState(0);
  async function send(files: FileList | null) {
    if (!files?.length || busy) return;
    const chosen = Array.from(files);
    setBusy(true);
    setOverallSpeed(0);
    setRows(chosen.map((f) => ({ name: f.name, size: f.size, status: "waiting", loaded: 0, speed: 0 })));
    const update = (i: number, patch: Partial<RowState>) => setRows((all) => all.map((r, j) => (j === i ? { ...r, ...patch } : r)));
    const overall = new SpeedMeter();
    let finished = 0;
    overall.add(0);
    for (const [i, file] of chosen.entries()) {
      const meter = new SpeedMeter();
      meter.add(0);
      update(i, { status: "uploading" });
      try {
        await uploadPublicFile(token, file, (loaded) => {
          meter.add(loaded);
          overall.add(finished + loaded);
          setOverallSpeed(overall.speed());
          update(i, { loaded, speed: meter.speed() });
        });
        update(i, { status: "done", loaded: file.size, speed: 0 });
      } catch (e) {
        update(i, { status: "failed", speed: 0, error: e instanceof Error ? e.message : "Upload failed" });
      }
      finished += file.size;
    }
    setOverallSpeed(0);
    setBusy(false);
    void link.refetch();
  }
  const total = rows.reduce((n, r) => n + r.size, 0);
  const sent = rows.reduce((n, r) => n + (r.status === "done" ? r.size : r.loaded), 0);
  return <PublicLayout>
    <h1 className="mb-4 font-serif text-3xl">Upload files</h1>
    {link.isPending ? <p>Opening link…</p> : link.isError ? <Failure error={link.error} /> : <>
      <p className="mb-3 text-fg2">{link.data.uploadLink.owner} requested files for {link.data.uploadLink.folder}.</p>
      {link.data.uploadLink.maxFileSize > 0 && <p className="text-sm text-muted">Maximum file size {formatBytes(link.data.uploadLink.maxFileSize)}</p>}
      {link.data.uploadLink.allowedTypes?.length > 0 && <p className="text-sm text-muted">Allowed types {link.data.uploadLink.allowedTypes.join(", ")}</p>}
      <label className="mt-5 block text-sm font-bold">Choose files
        <input className="mt-2 block" type="file" multiple disabled={busy} onChange={(e) => { void send(e.target.files); e.target.value = ""; }} />
      </label>
      {rows.length > 0 && <div className="mt-4 grid gap-1.5">
        <p role="status" className="text-sm font-semibold">{summaryText(rows, overallSpeed, busy)}</p>
        <Bar label="Overall progress" value={total > 0 ? Math.min(100, sent * 100 / total) : busy ? 0 : 100} />
      </div>}
      <ul aria-live="polite" className="mt-4 divide-y divide-line text-sm">
        {rows.map((r, i) => <li key={i} className="grid gap-1.5 py-2.5">
          <p className="min-w-0 truncate font-semibold" title={r.name}>{r.name}</p>
          {r.status !== "failed" && <Bar label={`${r.name} progress`} value={r.status === "done" ? 100 : r.size > 0 ? Math.min(100, r.loaded * 100 / r.size) : 0} />}
          <p className={`font-mono text-xs ${r.status === "failed" ? "text-danger" : "text-muted"}`}>{rowText(r)}</p>
        </li>)}
      </ul>
    </>}
  </PublicLayout>;
}
