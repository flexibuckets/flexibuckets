import { useState } from "react";
import { useQuery } from "@tanstack/react-query";

import { api } from "@/api/client";
import { formatBytes, formatRelative } from "@/lib/format";
import { Action, Loading, Page, Panel, useResource } from "./common";

type Log = { id: string; action: string; resourceName?: string; resourceType?: string; createdAt: string; user: { email: string; name?: string } };
export function ActivityPage() {
  const [offset, setOffset] = useState(0);
  const [action, setAction] = useState("");
  const path = `/audit-logs?offset=${offset}&limit=50&action=${encodeURIComponent(action)}`;
  const logs = useResource<{ logs: Log[]; total: number; nextOffset?: number }>(path);
  return <Page title="Activity"><label className="grid gap-1 text-sm">Filter by action<input className="rounded-ctl border border-line bg-card p-2" value={action} onChange={(e) => { setAction(e.target.value.toUpperCase()); setOffset(0); }} placeholder="FILE_UPLOAD" /></label>
    <Loading pending={logs.isPending} error={logs.error}>{logs.data && <Panel title={`${logs.data.total} events`}>
      {!logs.data.logs.length && <p className="text-muted">No activity found.</p>}
      <ul className="divide-y divide-line">{logs.data.logs.map((l) => <li key={l.id} className="flex flex-wrap justify-between gap-2 py-2"><span>{l.action} · {l.resourceName || l.resourceType || "Account"}</span><span className="text-sm text-muted">{l.user.name || l.user.email} · {formatRelative(l.createdAt)}</span></li>)}</ul>
      <div className="flex gap-2">{offset > 0 && <Action onClick={() => setOffset(Math.max(0, offset - 50))}>Previous</Action>}
        {logs.data.nextOffset !== undefined && <Action onClick={() => setOffset(logs.data!.nextOffset!)}>Next</Action>}</div>
    </Panel>}</Loading>
  </Page>;
}

type Stats = { bytes: number; files: number; folders: number; trash: { bytes: number; files: number }; perBucket: { id: string; name: string; bytes: number; files: number }[] };
export function StatsPage() {
  const stats = useQuery({ queryKey: ["storage-overview"], queryFn: async () => (await api<{ stats: Stats }>("/stats")).stats });
  return <Page title="Storage overview"><Loading pending={stats.isPending} error={stats.error}>{stats.data && <>
    <Panel title="Your storage"><p>{formatBytes(stats.data.bytes)} · {stats.data.files} files · {stats.data.folders} folders</p>
      <p className="text-muted">Trash {formatBytes(stats.data.trash.bytes)} · {stats.data.trash.files} files</p></Panel>
    <Panel title="Buckets">{stats.data.perBucket.map((b) => <div key={b.id} className="flex justify-between gap-2 border-b border-line py-2"><a className="text-accent underline" href={`/b/${encodeURIComponent(b.id)}`}>{b.name}</a><span>{formatBytes(b.bytes)} · {b.files} files</span></div>)}</Panel>
  </>}</Loading></Page>;
}
