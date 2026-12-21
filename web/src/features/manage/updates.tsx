import { useEffect, useState } from "react";
import { useQuery, useQueryClient } from "@tanstack/react-query";
import { toast } from "sonner";

import { api } from "@/api/client";
import { Action, confirmAction, Loading, Panel, useChange } from "./common";

export type Updater = { installed: boolean; running: boolean; state: string; version?: string; fromVersion?: string; message?: string; backup?: string; changedAt?: string; requested?: string };
export type Release = { currentVersion: string; latestVersion: string; updateAvailable: boolean; releaseNotes: string; htmlUrl: string; publishedAt: string; howToUpdate: string; updater: Updater };
type Auto = { enabled: boolean; hour: number };

const busyStates = ["pulling", "backing-up", "restarting"];
const stateText: Record<string, string> = { pulling: "Downloading", "backing-up": "Backing up the database", restarting: "Restarting" };

export function isBusy(u?: Updater) {
  return !!u && (!!u.requested || busyStates.includes(u.state));
}

// Updates shows whether a release is out and, when the updater container is
// running, installs it: the updater downloads it, backs up the database,
// restarts the app and puts the old version back if the new one won't start.
export function Updates() {
  const qc = useQueryClient();
  const [force, setForce] = useState(false);
  const release = useQuery({ queryKey: ["manage", "updates", force], queryFn: () => api<{ release: Release }>(`/admin/updates${force ? "?force=1" : ""}`), retry: false });
  const [target, setTarget] = useState<string>();
  const status = useQuery({
    queryKey: ["updater-status"], queryFn: () => api<{ updater: Updater; currentVersion: string }>("/admin/updates/status"), retry: false,
    enabled: !!target || isBusy(release.data?.release.updater), refetchInterval: 2000,
  });
  const updater = status.data?.updater ?? release.data?.release.updater;
  const current = status.data?.currentVersion ?? release.data?.release.currentVersion;

  // The app restarts during an upgrade; once the new version answers, reload.
  useEffect(() => {
    if (target && current === target) {
      toast.success(`Upgraded to version ${target}`);
      window.location.reload();
    }
  }, [target, current]);
  useEffect(() => {
    if (target && updater?.state === "failed" && updater.version === target && !updater.requested) {
      setTarget(undefined);
      void qc.invalidateQueries({ queryKey: ["manage", "updates"] });
    }
  }, [target, updater, qc]);

  async function upgrade(version: string) {
    try {
      await api("/admin/updates/apply", { method: "POST", body: { version } });
      setTarget(version);
    } catch (e) { toast.error(e instanceof Error ? e.message : "Could not start the upgrade"); }
  }

  const r = release.data?.release;
  const busy = !!target || isBusy(updater);
  return <Panel title="Updates">
    <Action onClick={() => { setForce(true); void qc.invalidateQueries({ queryKey: ["manage", "updates"] }); }}>Check for updates</Action>
    <Loading pending={release.isPending} error={release.error}>{r && <>
      <p>{r.updateAvailable ? <>Version <strong>{r.latestVersion}</strong> is available. You're running {r.currentVersion}.</> : <>You're running the latest version, {r.currentVersion}.</>}</p>
      {r.updateAvailable && r.releaseNotes && <details><summary className="cursor-pointer text-sm font-semibold">Release notes</summary>
        <pre className="mt-2 max-h-60 overflow-y-auto whitespace-pre-wrap rounded border border-line p-3 text-xs text-muted">{r.releaseNotes}</pre></details>}
      {r.updateAvailable && r.htmlUrl && <p className="text-sm"><a className="underline" href={r.htmlUrl} target="_blank" rel="noreferrer">View the release on GitHub</a></p>}

      {busy && <p role="status">{stateText[updater?.state ?? ""] ?? "Starting the upgrade"} {target ?? updater?.version}… The app restarts on its own and this page reloads when it's back.</p>}
      {!busy && updater?.state === "failed" && updater.message && <p role="alert" className="text-fg2">Last upgrade failed: {updater.message}</p>}
      {!busy && r.updateAvailable && updater?.running && <Action onClick={() => confirmAction(
        `Upgrade from ${r.currentVersion} to ${r.latestVersion}? The database is backed up first. The app restarts and is unavailable for about a minute. If the new version doesn't start, the old one is put back.`,
        () => void upgrade(r.latestVersion))}>Upgrade to {r.latestVersion}</Action>}
      {!busy && r.updateAvailable && updater?.installed && !updater.running && <p className="text-sm text-muted">The updater container isn't running, so the app can't upgrade itself. Start it with <code>docker compose up -d updater</code> in the install folder.</p>}
      {r.updateAvailable && !updater?.installed && <p className="text-sm text-muted">{r.howToUpdate}</p>}
    </>}</Loading>
    {updater?.installed && <AutoUpgrade />}
  </Panel>;
}

function AutoUpgrade() {
  const auto = useQuery({ queryKey: ["manage", "auto-upgrade"], queryFn: () => api<{ autoUpgrade: Auto }>("/admin/updates/auto"), retry: false });
  const change = useChange();
  const a = auto.data?.autoUpgrade;
  const save = (next: Auto) => void change("/admin/updates/auto", "PUT", next);
  return <Loading pending={auto.isPending} error={auto.error}>{a && <div className="flex flex-wrap items-center gap-2 border-t border-line pt-3">
    <label className="flex items-center gap-2"><input type="checkbox" checked={a.enabled} onChange={(e) => save({ ...a, enabled: e.target.checked })} />Install new releases automatically</label>
    <label className="flex items-center gap-2 text-sm">at
      <select aria-label="Hour (UTC)" value={a.hour} disabled={!a.enabled} onChange={(e) => save({ ...a, hour: Number(e.target.value) })} className="rounded border border-line bg-card px-2 py-1">
        {Array.from({ length: 24 }, (_, h) => <option key={h} value={h}>{String(h).padStart(2, "0")}:00</option>)}
      </select>UTC</label>
  </div>}</Loading>;
}
