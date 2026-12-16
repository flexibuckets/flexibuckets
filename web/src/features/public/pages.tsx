import { useQuery } from "@tanstack/react-query";
import { useState } from "react";

import { api, ApiError } from "@/api/client";
import type { Upload } from "@/api/uploads";
import { Button } from "@/components/ui/button";
import { Logo } from "@/components/ui/logo";
import { putWithProgress } from "@/features/uploads/xhr";
import { formatBytes } from "@/lib/format";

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
export async function uploadPublicFile(token: string, file: File, progress: (percent: number) => void) {
  const base = `upload-links/${encodeURIComponent(token)}/uploads`;
  const { upload } = await publicApi<{ upload: Upload }>(base, "POST", { name: file.name, size: file.size, type: file.type || "application/octet-stream" });
  const target = `${base}/${encodeURIComponent(upload.id)}`;
  try {
    if (upload.mode === "single" && upload.url) {
      await putWithProgress(upload.url, file, { contentType: file.type || "application/octet-stream", onProgress: (n) => progress(file.size ? Math.round(n * 100 / file.size) : 100) });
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
        await putWithProgress(url, part, { onProgress: (bytes) => progress(Math.round((sent + bytes) * 100 / file.size)) });
        sent += part.size;
      }
    } else throw new Error("The server did not provide an upload URL.");
    await publicApi(`${target}/complete`, "POST");
    progress(100);
  } catch (error) {
    try { await publicApi(target, "DELETE"); } catch { /* The server expires abandoned uploads. */ }
    throw error;
  }
}

export function PublicUploadPage({ token }: { token: string }) {
  const link = useQuery({ queryKey: ["public-upload", token], queryFn: () => publicApi<{ uploadLink: UploadLink }>(`upload-links/${encodeURIComponent(token)}`), retry: false });
  const [busy, setBusy] = useState(false);
  const [messages, setMessages] = useState<string[]>([]);
  const [progress, setProgress] = useState(0);
  async function send(files: FileList | null) {
    if (!files?.length || busy) return;
    setBusy(true);
    setMessages([]);
    for (const file of Array.from(files)) {
      setProgress(0);
      try {
        await uploadPublicFile(token, file, setProgress);
        setMessages((m) => [...m, `${file.name} uploaded`]);
      } catch (e) {
        setMessages((m) => [...m, `${file.name} couldn’t be uploaded: ${e instanceof Error ? e.message : "Upload failed"}`]);
      }
    }
    setBusy(false);
    void link.refetch();
  }
  return <PublicLayout>
    <h1 className="mb-4 font-serif text-3xl">Upload files</h1>
    {link.isPending ? <p>Opening link…</p> : link.isError ? <Failure error={link.error} /> : <>
      <p className="mb-3 text-fg2">{link.data.uploadLink.owner} requested files for {link.data.uploadLink.folder}.</p>
      {link.data.uploadLink.maxFileSize > 0 && <p className="text-sm text-muted">Maximum file size {formatBytes(link.data.uploadLink.maxFileSize)}</p>}
      {link.data.uploadLink.allowedTypes?.length > 0 && <p className="text-sm text-muted">Allowed types {link.data.uploadLink.allowedTypes.join(", ")}</p>}
      <label className="mt-5 block text-sm font-bold">Choose files
        <input className="mt-2 block" type="file" multiple disabled={busy} onChange={(e) => { void send(e.target.files); e.target.value = ""; }} />
      </label>
      {busy && <p role="status" className="mt-3">Uploading {progress}%</p>}
      <ul aria-live="polite" className="mt-4 space-y-1 text-sm">{messages.map((m, i) => <li key={i}>{m}</li>)}</ul>
    </>}
  </PublicLayout>;
}
