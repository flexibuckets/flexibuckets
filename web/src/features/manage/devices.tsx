import { useState } from "react";
import { Action, confirmAction, Loading, Panel, useChange, useResource } from "./common";
import { BackupProgress, useDeviceProgress, type Device } from "@/features/devices/backup-progress";
import { Button } from "@/components/ui/button";
import { useQuery } from "@tanstack/react-query";
import { me } from "@/api/auth";
import { queryKeys } from "@/api/client";
import { QRCodeSVG } from "qrcode.react";
import { pairLink } from "./pair-link";

type Policy = { id: string; name: string; prefixes: string[] | null };

function ScopeEditor({ device, buckets }: { device: Device; buckets: Policy[] }) {
  const change = useChange();
  const [restricted, setRestricted] = useState(device.scope !== null);
  const [rows, setRows] = useState(() => (device.scope ?? []).map((s) => ({ bucketId: s.bucketId, paths: s.prefixes.join("\n") })));
  return <details className="w-full rounded-ctl border border-line p-3">
    <summary className="cursor-pointer font-bold">Device write scope</summary>
    <form className="mt-3 grid gap-3" onSubmit={async (e) => {
      e.preventDefault();
      const scope = restricted ? rows.map((r) => ({ bucketId: r.bucketId, prefixes: r.paths.trim() ? r.paths.split("\n").map((p) => p.trim()).filter(Boolean) : [""] })) : null;
      await change("/devices/" + encodeURIComponent(device.id), "PATCH", { scope });
    }}>
      <label className="flex gap-2"><input type="checkbox" checked={restricted} onChange={(e) => setRestricted(e.target.checked)} /> Restrict to selected buckets</label>
      {restricted && <>
        <p className="text-sm text-muted">An empty list blocks all writes. Leave folder paths blank to allow the whole bucket.</p>
        {rows.map((r, i) => <div key={i} className="grid gap-2 rounded-ctl border border-line p-2">
          <label className="grid gap-1">Bucket
            <select className="rounded-ctl border border-line bg-card p-2" required value={r.bucketId} onChange={(e) => setRows(rows.map((v, j) => j === i ? { ...v, bucketId: e.target.value } : v))}>
              <option value="">Choose a bucket</option>{buckets.map((b) => <option key={b.id} value={b.id}>{b.name}</option>)}
            </select>
          </label>
          <label className="grid gap-1">Folder paths, one per line
            <textarea className="rounded-ctl border border-line bg-card p-2" value={r.paths} onChange={(e) => setRows(rows.map((v, j) => j === i ? { ...v, paths: e.target.value } : v))} />
          </label>
          <Button variant="ghost" className="justify-self-start" onClick={() => setRows(rows.filter((_, j) => j !== i))}>Remove bucket</Button>
        </div>)}
        <Button variant="secondary" className="justify-self-start" onClick={() => setRows([...rows, { bucketId: "", paths: "" }])}>Add bucket</Button>
      </>}
      <Button type="submit" variant="secondary" className="justify-self-start">Save device scope</Button>
    </form>
  </details>;
}

function PolicyEditor({ policy }: { policy: Policy }) {
  const change = useChange();
  const [mode, setMode] = useState(policy.prefixes === null ? "all" : policy.prefixes.length ? "folders" : "none");
  const [paths, setPaths] = useState((policy.prefixes ?? []).join("\n"));
  return <form className="grid gap-2" onSubmit={async (e) => {
    e.preventDefault();
    const prefixes = mode === "all" ? null : mode === "none" ? [] : paths.split("\n").map((p) => p.trim()).filter(Boolean);
    await change("/devices/policies/" + encodeURIComponent(policy.id), "PUT", { prefixes });
  }}>
    <label className="grid gap-1">{policy.name}
      <select className="rounded-ctl border border-line bg-card p-2" value={mode} onChange={(e) => setMode(e.target.value)}>
        <option value="all">All folders</option><option value="folders">Approved folders</option><option value="none">No device writes</option>
      </select>
    </label>
    {mode === "folders" && <label className="grid gap-1 text-sm">Relative folder paths, one per line
      <textarea className="rounded-ctl border border-line bg-card p-2" value={paths} required onChange={(e) => setPaths(e.target.value)} />
    </label>}
    <Button type="submit" variant="secondary" className="justify-self-start">Save policy</Button>
  </form>;
}

export function DevicesPage() {
  const user = useQuery({ queryKey: queryKeys.me, queryFn: me });
  const devices = useDeviceProgress();
  const policies = useResource<{ policies: Policy[] }>("/devices/policies");
  const change = useChange();
  const [code, setCode] = useState("");
  // The server's public address. Older servers don't send it, and a server
  // without PUBLIC_URL can't know it, so fall back to this page's address.
  const [server, setServer] = useState("");
  // On by default: the phone app needs it, and the code is one-time and short-lived.
  const [fullAccess, setFullAccess] = useState(true);
  return <>
    <Panel title="Pair a device">
      <p>Generate a one-time code. Scan the QR code with the FlexiBuckets phone app, or enter the code in the desktop app. Codes expire after 10 minutes.</p>
      <label className="flex items-start gap-2">
        <input type="checkbox" className="mt-1" checked={fullAccess} onChange={(e) => setFullAccess(e.target.checked)} />
        <span><span className="font-bold">Full app access</span>
          <span className="block text-sm text-muted">Use the device like the web app: browse, preview, download and upload files. Turn this off for a device that only backs up folders.</span></span>
      </label>
      <Action onClick={() => void change<{ code: string; server?: string }>("/devices/pairings", "POST", { canRead: fullAccess }).then((r) => {
        if (r) { setCode(r.code); setServer(r.server || window.location.origin); }
      })}>Generate pairing code</Action>
      {code && <p role="status" className="break-all font-mono">{code}</p>}
      {code && <div className="grid justify-items-start gap-1">
        <QRCodeSVG value={pairLink(server, code)} role="img" aria-label="Pairing QR code" size={176} marginSize={2} className="rounded-ctl bg-white" />
        <span className="text-sm text-muted">{server}</span>
      </div>}
    </Panel>
    <Panel title="Paired devices"><Loading pending={devices.isPending} error={devices.error}>
      {devices.data?.devices.length === 0 && <p>No devices paired yet.</p>}
      {devices.data?.devices.map((d) => <div key={d.id} className="flex flex-wrap items-center gap-3 border-t border-line py-2">
        <span>{d.name} · {d.platform} · {d.revokedAt ? "Revoked" : d.lastSeen ? "Last seen " + new Date(d.lastSeen).toLocaleString() : "Paired"}{user.data?.isAdmin && d.userEmail ? ` · ${d.userEmail}` : ""}</span>
        {!d.revokedAt && <Action danger onClick={() => confirmAction("Revoke this device?", () => void change("/devices/" + encodeURIComponent(d.id), "DELETE"))}>Revoke</Action>}
        {!d.revokedAt && user.data && d.userId === user.data.id && <label className="flex gap-2">
          <input type="checkbox" aria-label={`Full app access for ${d.name}`} checked={d.canRead} onChange={(e) => void change("/devices/" + encodeURIComponent(d.id) + "/read", "PATCH", { canRead: e.target.checked })} /> Full app access
        </label>}
        {!d.revokedAt && <BackupProgress progress={d.progress} />}
        {!d.revokedAt && user.data?.isAdmin && <ScopeEditor key={JSON.stringify(d.scope)} device={d} buckets={policies.data?.policies ?? []} />}
      </div>)}
    </Loading></Panel>
    <Panel title="Approved folders">
      <p>Control where devices can write in each bucket. Team admins manage shared buckets.</p>
      <Loading pending={policies.isPending} error={policies.error}>
        {policies.data?.policies.length === 0 && <p>No bucket policies to manage.</p>}
        {policies.data?.policies.map((p) => <PolicyEditor key={p.id + JSON.stringify(p.prefixes)} policy={p} />)}
      </Loading>
    </Panel>
  </>;
}
