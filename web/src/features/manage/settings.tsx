import { useState } from "react";
import { toast } from "sonner";

import type { User } from "@/api/auth";
import { api, queryKeys } from "@/api/client";
import { useQueryClient, useQuery } from "@tanstack/react-query";
import { me } from "@/api/auth";
import { formatBytes } from "@/lib/format";
import { Action, confirmAction, Form, Loading, Page, Panel, Secret, useChange, useResource } from "./common";
import { DevicesPage } from "./devices";

type Key = { id: string; name: string; hint?: string; readOnly: boolean; expiresAt: string | null; expired: boolean; key?: string };
type Hook = { id: string; url: string; events: string[]; description: string; enabled: boolean; secret?: string };
type Settings = { allowSignups: boolean; emailConfigured: boolean; server: { version: string; publicUrl: string; deploymentMode: string; trashRetentionHours: number; maxBucketsPerUser: number } };
type Domain = { domain: string; https: boolean; effectiveUrl: string; envUrl: string; managedProxy: boolean; cors?: { applied: number; failed: number; skipped: number } };
type Email = { configured: boolean; provider: string | null; from: string; smtp?: { host: string; port: number; user: string; secure: boolean; passwordSet: boolean } | null };

function Profile() {
  const qc = useQueryClient();
  const user = useQuery({ queryKey: queryKeys.me, queryFn: me });
  const change = useChange();
  return <><Panel title="Profile"><Loading pending={user.isPending} error={user.error}>{user.data && <>
    <p className="text-muted">{user.data.email}</p>
    <Form key={user.data.name} fields={[{ name: "name", label: "Name", value: user.data.name ?? "", required: true }]} submit={async (v) => {
      const res = await change<{ user: User }>("/auth/me", "PATCH", v);
      if (res) qc.setQueryData(queryKeys.me, res.user);
      return !!res;
    }} />
  </>}</Loading></Panel><Panel title="Change password"><Form fields={[{ name: "currentPassword", label: "Current password", type: "password", required: true }, { name: "newPassword", label: "New password", type: "password", required: true }]} label="Change password" submit={async (v) => !!await change("/auth/password", "PUT", v)} /></Panel></>;
}

function Keys() {
  const keys = useResource<{ apiKeys: Key[] }>("/api-keys");
  const change = useChange();
  const [secret, setSecret] = useState("");
  const [editing, setEditing] = useState("");
  const fields = (k?: Key) => [{ name: "name", label: "Key name", value: k?.name ?? "", required: true },
    ...(!k ? [{ name: "access", label: "Access", options: ["Read and write", "Read only"], value: "Read and write" }] : []),
    { name: "expiry", label: "Expires (optional, UTC)", type: "datetime-local", value: k?.expiresAt?.slice(0, 16) ?? "" }];
  async function save(v: Record<string, string>, k?: Key) {
    const res = await change<{ apiKey: Key }>(k ? `/api-keys/${k.id}` : "/api-keys", k ? "PATCH" : "POST", {
      name: v.name, ...(!k ? { readOnly: v.access === "Read only" } : {}), expiresAt: v.expiry ? new Date(v.expiry + "Z").toISOString() : null,
    });
    if (res?.apiKey.key) setSecret(res.apiKey.key);
    if (res) setEditing("");
    return !!res;
  }
  return <><Panel title="Create API key"><Form fields={fields()} label="Create key" submit={(v) => save(v)} /></Panel>
    {secret && <Secret value={secret} close={() => setSecret("")} />}
    <Loading pending={keys.isPending} error={keys.error}>{!keys.data?.apiKeys.length ? <p className="text-muted">No API keys yet.</p> : keys.data.apiKeys.map((k) => <Panel key={k.id} title={k.name}>
      <p className="text-muted">{k.hint ? `flex_…${k.hint}` : "API key"} · {k.readOnly ? "Read only" : "Read and write"}{k.expired && " · Expired"}</p>
      <div className="flex flex-wrap gap-2"><Action onClick={() => setEditing(editing === k.id ? "" : k.id)}>Edit</Action>
        <Action onClick={() => confirmAction("Regenerate this key? The old key will stop working.", () => void change<{ apiKey: Key }>(`/api-keys/${k.id}/regenerate`, "POST").then((r) => r?.apiKey.key && setSecret(r.apiKey.key)))}>Regenerate</Action>
        <Action danger onClick={() => confirmAction("Delete this key?", () => void change(`/api-keys/${k.id}`, "DELETE"))}>Delete</Action></div>
      {editing === k.id && <Form fields={fields(k)} submit={(v) => save(v, k)} />}
    </Panel>)}</Loading></>;
}

function Deliveries({ id }: { id: string }) {
  const data = useResource<{ deliveries: { id: string; event: string; status: string; attempts: number; lastError?: string }[] }>(`/webhooks/${id}/deliveries`);
  const change = useChange();
  return <Loading pending={data.isPending} error={data.error}>{!data.data?.deliveries.length ? <p>No deliveries yet.</p> : data.data.deliveries.map((d) => <div key={d.id} className="flex flex-wrap items-center gap-2 border-t border-line py-2">
    <span>{d.event} · {d.status} · {d.attempts} attempts {d.lastError}</span><Action onClick={() => void change(`/webhooks/${id}/deliveries/${d.id}/redeliver`, "POST")}>Redeliver</Action>
  </div>)}</Loading>;
}

function Webhooks() {
  const hooks = useResource<{ webhooks: Hook[] }>("/webhooks");
  const events = useResource<{ events: string[] }>("/webhooks/events");
  const change = useChange();
  const [secret, setSecret] = useState("");
  const [selected, setSelected] = useState<string[]>([]);
  const [delivery, setDelivery] = useState("");
  const [editing, setEditing] = useState("");
  async function save(v: Record<string, string>, h?: Hook) {
    const r = await change<{ webhook: Hook }>(h ? `/webhooks/${h.id}` : "/webhooks", h ? "PATCH" : "POST", { url: v.url, description: v.description, events: selected });
    if (r?.webhook.secret) setSecret(r.webhook.secret);
    if (r) { setSelected([]); setEditing(""); }
    return !!r;
  }
  const eventPicker = <fieldset className="grid gap-1 sm:grid-cols-2"><legend className="font-bold">Events</legend>
    {events.data?.events.map((e) => <label key={e} className="flex items-center gap-2 text-sm"><input type="checkbox" checked={selected.includes(e)} onChange={(v) => setSelected(v.target.checked ? [...selected, e] : selected.filter((s) => s !== e))} />{e}</label>)}
  </fieldset>;
  return <><Panel title="Create webhook">{eventPicker}<Form fields={[{ name: "url", label: "Endpoint URL", type: "url", required: true }, { name: "description", label: "Description" }]} label="Create webhook" submit={(v) => save(v)} /></Panel>
    {secret && <Secret value={secret} close={() => setSecret("")} />}
    <Loading pending={hooks.isPending} error={hooks.error}>{!hooks.data?.webhooks.length ? <p className="text-muted">No webhooks yet.</p> : hooks.data.webhooks.map((h) => <Panel key={h.id} title={h.description || h.url}>
      <p className="break-all text-muted">{h.url} · {h.enabled ? "Enabled" : "Disabled"}</p><p className="text-sm">{h.events.join(", ")}</p>
      <div className="flex flex-wrap gap-2"><Action onClick={() => { setEditing(editing === h.id ? "" : h.id); setSelected(h.events); }}>Edit</Action>
        <Action onClick={() => void change(`/webhooks/${h.id}`, "PATCH", { enabled: !h.enabled })}>{h.enabled ? "Disable" : "Enable"}</Action>
        <Action onClick={() => void change(`/webhooks/${h.id}/test`, "POST")}>Test</Action>
        <Action onClick={() => setDelivery(delivery === h.id ? "" : h.id)}>Deliveries</Action>
        <Action onClick={() => confirmAction("Rotate the signing secret?", () => void change<{ webhook: Hook }>(`/webhooks/${h.id}/rotate-secret`, "POST").then((r) => r?.webhook.secret && setSecret(r.webhook.secret)))}>Rotate secret</Action>
        <Action danger onClick={() => confirmAction("Delete this webhook?", () => void change(`/webhooks/${h.id}`, "DELETE"))}>Delete</Action></div>
      {editing === h.id && <>{eventPicker}<Form fields={[{ name: "url", label: "Endpoint URL", type: "url", value: h.url, required: true }, { name: "description", label: "Description", value: h.description }]} submit={(v) => save(v, h)} /></>}
      {delivery === h.id && <Deliveries id={h.id} />}
    </Panel>)}</Loading></>;
}

function Instance() {
  const settings = useResource<{ settings: Settings }>("/settings");
  const domain = useResource<{ domain: Domain }>("/settings/domain");
  const change = useChange();
  const [message, setMessage] = useState("");
  const d = domain.data?.domain;
  return <><Panel title="Instance"><Loading pending={settings.isPending} error={settings.error}>{settings.data && <>
    <p>Version {settings.data.settings.server.version} · {settings.data.settings.server.deploymentMode}</p>
    <label className="flex items-center gap-2"><input type="checkbox" checked={settings.data.settings.allowSignups} onChange={(e) => void change("/settings", "PATCH", { allowSignups: e.target.checked })} />Allow signups</label>
    <p className="text-sm text-muted">Trash retention {settings.data.settings.server.trashRetentionHours} hours · {settings.data.settings.server.maxBucketsPerUser} buckets per user</p>
  </>}</Loading></Panel>
    <Panel title="Domain"><Loading pending={domain.isPending} error={domain.error}>{d && <>
      <p>Effective URL {d.effectiveUrl || "Not set"}</p>
      <Form key={d.domain} fields={[{ name: "domain", label: "Domain", value: d.domain, required: true }, { name: "https", label: "Protocol", options: ["HTTPS", "HTTP"], value: d.https ? "HTTPS" : "HTTP" }]} submit={async (v) => !!await change("/settings/domain", "PUT", { domain: v.domain, https: v.https === "HTTPS" })} />
      <div className="flex flex-wrap gap-2"><Action onClick={() => void change<{ check: { message: string } }>("/settings/domain/check", "POST", {}).then((r) => r && setMessage(r.check.message))}>Check saved domain</Action>
        <Action onClick={() => void change<{ cors: { applied: number; failed: number; skipped: number } }>("/settings/domain/cors-sync", "POST").then((r) => r && setMessage(`CORS applied ${r.cors.applied}, failed ${r.cors.failed}, skipped ${r.cors.skipped}`))}>Sync bucket CORS</Action>
        {d.domain && <Action danger onClick={() => confirmAction("Remove the configured domain?", () => void change("/settings/domain", "DELETE"))}>Remove domain</Action>}</div>
      {d.cors && <p className="text-sm text-muted">CORS applied {d.cors.applied} · failed {d.cors.failed} · skipped {d.cors.skipped}</p>}
      {message && <p role="status">{message}</p>}
    </>}</Loading></Panel></>;
}

function EmailSettings() {
  const data = useResource<{ email: Email }>("/settings/email");
  const change = useChange();
  const [provider, setProvider] = useState("");
  const e = data.data?.email;
  const selected = provider || e?.provider || "SMTP";
  return <Panel title="Email"><Loading pending={data.isPending} error={data.error}>{e && <>
    <label className="grid gap-1">Provider<select className="rounded-ctl border border-line bg-card p-2" value={selected} onChange={(v) => setProvider(v.target.value)}><option>SMTP</option><option>RESEND</option></select></label>
    <Form key={`${selected}-${e.provider}`} fields={[{ name: "from", label: "From address", value: e.from, required: true }, ...(selected === "SMTP" ? [
      { name: "host", label: "SMTP host", value: e.smtp?.host ?? "", required: true }, { name: "port", label: "Port", type: "number", value: String(e.smtp?.port ?? 587) },
      { name: "user", label: "SMTP user", value: e.smtp?.user ?? "" }, { name: "password", label: "Password (leave blank to keep saved)", type: "password" },
      { name: "secure", label: "TLS", options: ["STARTTLS", "TLS"], value: e.smtp?.secure ? "TLS" : "STARTTLS" },
    ] : [{ name: "key", label: "Resend API key (leave blank to keep saved)", type: "password" }])]} submit={async (v) => !!await change("/settings/email", "PUT", {
      provider: selected, from: v.from, ...(selected === "SMTP" ? { smtp: { host: v.host, port: Number(v.port), user: v.user, secure: v.secure === "TLS", ...(v.password ? { password: v.password } : {}) } } : { resend: { ...(v.key ? { apiKey: v.key } : {}) } }),
    })} />
    {e.configured && <div className="flex flex-wrap gap-2"><Action onClick={() => void change("/settings/email/test", "POST", {}).then((r) => r && toast.success("Test email sent"))}>Send test</Action>
      <Action danger onClick={() => confirmAction("Disable email?", () => void change("/settings/email", "DELETE"))}>Disable email</Action></div>}
  </>}</Loading></Panel>;
}

function Backups() {
  const change = useChange();
  const [file, setFile] = useState<File | null>(null);
  return <Panel title="Backups"><p className="text-sm text-muted">Keep the keyword with the encrypted backup. Import merges records into this instance.</p>
    <Form fields={[{ name: "keyword", label: "Backup keyword, at least 12 characters without spaces", type: "password", required: true }]} label="Export backup" submit={async (v) => {
      const r = await change<{ backup: string; filename: string }>("/admin/backup/export", "POST", v);
      if (!r) return false;
      const url = URL.createObjectURL(new Blob([r.backup], { type: "application/octet-stream" }));
      const a = document.createElement("a"); a.href = url; a.download = r.filename; a.click(); URL.revokeObjectURL(url); return true;
    }} />
    <label className="grid gap-1">Backup file<input type="file" accept=".flexibak" onChange={(e) => setFile(e.target.files?.[0] ?? null)} /></label>
    <Form fields={[{ name: "keyword", label: "Import keyword", type: "password", required: true }]} label="Import backup" submit={async (v) => {
      if (!file) { toast.error("Choose a backup file first"); return false; }
      if (!window.confirm("Import this backup into the instance?")) return false;
      return !!await change("/admin/backup/import", "POST", { keyword: v.keyword, backup: await file.text() });
    }} />
  </Panel>;
}

function Health() {
  const health = useResource<{ health: { status: string; version: string; uptimeSeconds: number; database: { status: string; sizeBytes?: number }; server: { goVersion: string } } }>("/admin/health");
  const [release, setRelease] = useState<{ currentVersion: string; latestVersion: string; updateAvailable: boolean; howToUpdate: string }>();
  return <><Panel title="Health"><Loading pending={health.isPending} error={health.error}>{health.data && <>
    <p>{health.data.health.status} · {health.data.health.version} · {health.data.health.server.goVersion}</p>
    <p>Database {health.data.health.database.status} · {formatBytes(health.data.health.database.sizeBytes ?? 0)}</p>
  </>}</Loading></Panel><Panel title="Updates"><Action onClick={() => void api<{ release: NonNullable<typeof release> }>("/admin/updates?force=1").then((r) => setRelease(r.release)).catch((e: Error) => toast.error(e.message))}>Check for updates</Action>
    {release && <p>{release.updateAvailable ? `Version ${release.latestVersion} is available.` : `Current version ${release.currentVersion}.`} {release.howToUpdate}</p>}</Panel></>;
}

const sectionNames: Record<string, string> = { profile: "Profile", devices: "Devices", "api-keys": "API keys", webhooks: "Webhooks", instance: "Instance", email: "Email", backups: "Backups", health: "Health" };

export function SettingsPage({ section = "profile" }: { section?: string }) {
  const user = useQuery({ queryKey: queryKeys.me, queryFn: me });
  const sections = ["profile", "devices", "api-keys", "webhooks", ...(user.data?.isAdmin ? ["instance", "email", "backups", "health"] : [])];
  return <Page title="Settings"><nav aria-label="Settings" className="-mb-px flex gap-1 overflow-x-auto border-b border-line">{sections.map((s) => <a key={s} href={`/settings/${s}`} aria-current={s === section ? "page" : undefined} className={`whitespace-nowrap border-b-2 px-3 py-2 text-sm font-semibold ${s === section ? "border-accent text-text" : "border-transparent text-muted hover:text-text"}`}>{sectionNames[s]}</a>)}</nav>
    {section === "profile" && <Profile />}{section === "devices" && <DevicesPage />}{section === "api-keys" && <Keys />}{section === "webhooks" && <Webhooks />}
    {user.data?.isAdmin && <>{section === "instance" && <Instance />}{section === "email" && <EmailSettings />}{section === "backups" && <Backups />}{section === "health" && <Health />}</>}
    {!sections.includes(section) && <p role="alert">This settings page is unavailable.</p>}
  </Page>;
}
