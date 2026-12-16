import { useState } from "react";

import { listBuckets } from "@/api/buckets";
import { queryKeys } from "@/api/client";
import { useQuery } from "@tanstack/react-query";
import { formatBytes } from "@/lib/format";
import { Action, confirmAction, Form, Loading, Page, Panel, useChange, useResource } from "./common";

type Link = { id: string; url: string; bucketId: string; bucket: string; folder: string; maxFileSize: number; maxFileCount: number | null; filesReceived: number; allowedTypes: string[]; expiresAt: string | null; disabled: boolean; status: string };

export function UploadLinksPage() {
  const links = useResource<{ uploadLinks: Link[] }>("/upload-links");
  const buckets = useQuery({ queryKey: queryKeys.buckets, queryFn: listBuckets });
  const change = useChange();
  const [editing, setEditing] = useState<Link | null>(null);
  const [bucket, setBucket] = useState("");
  const writable = (buckets.data ?? []).filter((b) => b.access.permission !== "READ_ONLY");
  const fields = (l?: Link) => [
    { name: "folder", label: "Folder path", value: l?.folder ?? "public-uploads" },
    { name: "size", label: "Maximum bytes per file (0 for unlimited)", type: "number", value: String(l?.maxFileSize ?? 104857600) },
    { name: "count", label: "Maximum files (optional)", type: "number", value: l?.maxFileCount?.toString() ?? "" },
    { name: "types", label: "Allowed types, comma separated", value: l?.allowedTypes?.join(", ") ?? "" },
    { name: "expiry", label: "Expires (optional, UTC)", type: "datetime-local", value: l?.expiresAt?.slice(0, 16) ?? "" },
  ];
  async function save(v: Record<string, string>, l?: Link) {
    const result = await change(l ? `/upload-links/${l.id}` : `/buckets/${bucket || writable[0]?.id}/upload-links`, l ? "PATCH" : "POST", {
      folder: v.folder, maxFileSize: Number(v.size), maxFileCount: v.count ? Number(v.count) : null,
      allowedTypes: v.types.split(",").map((s) => s.trim()).filter(Boolean), expiresAt: v.expiry ? new Date(v.expiry + "Z").toISOString() : null,
    });
    if (result) setEditing(null);
    return !!result;
  }
  return <Page title="Upload links">
    <Panel title="Create a file request">
      {writable.length ? <><label className="grid gap-1 text-sm">Bucket<select className="rounded-ctl border border-line bg-card p-2" value={bucket || writable[0].id} onChange={(e) => setBucket(e.target.value)}>
        {writable.map((b) => <option key={b.id} value={b.id}>{b.name}</option>)}</select></label>
        <Form fields={fields()} label="Create link" submit={(v) => save(v)} /></> : <p className="text-muted">Connect a writable bucket to create an upload link.</p>}
    </Panel>
    <Loading pending={links.isPending} error={links.error}>
      {!links.data?.uploadLinks.length ? <p className="text-muted">No upload links yet.</p> : links.data.uploadLinks.map((l) => <Panel key={l.id} title={l.folder}>
        <p className="text-sm text-muted">{l.bucket} · {l.status} · {l.filesReceived} received · {l.maxFileSize ? formatBytes(l.maxFileSize) : "Unlimited"}</p>
        <a className="break-all text-accent underline" href={l.url}>{l.url}</a>
        <div className="flex flex-wrap gap-2"><Action onClick={() => setEditing(editing?.id === l.id ? null : l)}>Edit</Action>
          <Action onClick={() => void change(`/upload-links/${l.id}`, "PATCH", { disabled: !l.disabled })}>{l.disabled ? "Enable" : "Disable"}</Action>
          <Action danger onClick={() => confirmAction("Delete this upload link?", () => void change(`/upload-links/${l.id}`, "DELETE"))}>Delete</Action></div>
        {editing?.id === l.id && <Form fields={fields(l)} submit={(v) => save(v, l)} />}
      </Panel>)}
    </Loading>
  </Page>;
}
