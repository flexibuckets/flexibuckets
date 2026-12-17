import { useQuery } from "@tanstack/react-query";
import { Link } from "@tanstack/react-router";

import { api, queryKeys } from "@/api/client";
import { listBuckets } from "@/api/buckets";
import { formatBytes, formatDuration, formatRelative } from "@/lib/format";

export type DeviceProgress = {
  state: "idle" | "scanning" | "uploading" | "paused" | "error";
  mappingId: string; localPath: string; bucketId: string; prefix: string;
  file: string; fileBytes: number; fileSize: number;
  filesDone: number; filesTotal: number; bytesDone: number; bytesTotal: number;
  speed: number; eta: number | null; updatedAt: string; stale?: boolean;
};
export type Scope = { bucketId: string; prefixes: string[] };
export type Device = {
  id: string; name: string; platform: string; userId: string; userEmail: string; canRead: boolean; lastSeen: string | null;
  revokedAt: string | null; scope: Scope[] | null; progress: DeviceProgress | null;
};

const isActive = (p: DeviceProgress | null | undefined): p is DeviceProgress =>
  !!p && !p.stale && (p.state === "uploading" || p.state === "scanning");

const percent = (done: number, total: number) => (total > 0 ? Math.min(100, Math.floor((done / total) * 100)) : 0);

/** One shared request: same key as DevicesPage's useResource("/devices"). */
export function useDeviceProgress() {
  return useQuery({
    queryKey: ["manage", "/devices"],
    queryFn: () => api<{ devices: Device[] }>("/devices"),
    retry: false,
    refetchInterval: (q) => (q.state.data?.devices.some((d) => isActive(d.progress)) ? 3000 : 30000),
  });
}

/**
 * How long ago a stale device last reported. The server only marks progress
 * stale after 30 s, so this never says "just now", and it counts seconds
 * below a minute, where formatRelative would round to "just now".
 */
export function lastUpdate(iso: string, now: Date = new Date()): string {
  const seconds = Math.max(30, Math.floor((now.getTime() - new Date(iso).getTime()) / 1000));
  return seconds < 60 ? `${seconds} s ago` : formatRelative(iso, now);
}

export function BackupProgress({ progress: p }: { progress: DeviceProgress | null }) {
  const buckets = useQuery({ queryKey: queryKeys.buckets, queryFn: listBuckets, enabled: !!p });
  if (!p) return null;
  const bucket = buckets.data?.find((b) => b.id === p.bucketId)?.name ?? p.bucketId;
  const pct = percent(p.bytesDone, p.bytesTotal);
  const live = p.state === "uploading" || p.state === "scanning";
  const stale = p.stale ? <> · last update {lastUpdate(p.updatedAt)}</> : null;

  let body;
  if (live && p.stale) body = <p className="text-fg2">Not reporting{stale}</p>;
  else if (live) {
    body = <>
      <div role="progressbar" aria-label="Backup progress" aria-valuemin={0} aria-valuemax={100} aria-valuenow={pct} className="h-1.5 overflow-hidden rounded-full bg-fill-hover">
        <div className="h-full bg-accent" style={{ width: `${pct}%` }} />
      </div>
      <p className="font-mono text-xs text-fg2">
        {p.filesDone} of {p.filesTotal} files · {formatBytes(p.bytesDone)} of {formatBytes(p.bytesTotal)} · {formatBytes(p.speed)}/s{p.eta !== null && ` · ${formatDuration(p.eta)} left`}
      </p>
      {p.file && <p className="truncate text-sm text-fg2" title={p.file}>Now: {p.file}</p>}
    </>;
  } else if (p.state === "idle") {
    body = <p className="text-fg2">{p.filesDone > 0 ? `Up to date · ${p.filesDone} files backed up in the last run` : "Up to date"}{stale}</p>;
  } else body = <p className="text-fg2">{p.state === "paused" ? "Paused" : "Needs attention on the device"}{stale}</p>;

  return <div className="basis-full space-y-1.5 text-sm">
    <p className="truncate text-fg2" title={`${p.localPath} → ${bucket}/${p.prefix}`}>{p.localPath} → {bucket}/{p.prefix}</p>
    {body}
  </div>;
}

export function BackupBanner() {
  const { data } = useDeviceProgress();
  const active = (data?.devices ?? []).filter((d) => isActive(d.progress));
  if (active.length === 0) return null;
  const done = active.reduce((n, d) => n + d.progress!.bytesDone, 0);
  const total = active.reduce((n, d) => n + d.progress!.bytesTotal, 0);
  const eta = active.length === 1 ? active[0].progress!.eta : null;
  const text = `Backing up from ${active.length === 1 ? active[0].name : `${active.length} devices`} · ${percent(done, total)}%${eta !== null ? ` · ${formatDuration(eta)} left` : ""}`;
  return <div aria-live="polite" className="bg-accent/10 text-sm">
    <Link to="/settings/$section" params={{ section: "devices" }} className="block px-4 py-1.5 text-fg hover:bg-accent/15 focus-visible:outline-2 focus-visible:outline-accent min-[860px]:px-7">{text}</Link>
  </div>;
}
