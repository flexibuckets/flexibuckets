import { useState } from "react";

import { Button } from "@/components/ui/button";

// Free wildcard DNS services: <ip>.<service> resolves to <ip>, so a server
// without a domain still gets a host name and an HTTPS certificate.
export const freeDomainServices = ["sslip.io", "nip.io", "traefik.me"] as const;
type Kind = "own" | (typeof freeDomainServices)[number];

const ipv4 = /^(25[0-5]|2[0-4]\d|1\d\d|[1-9]?\d)(\.(25[0-5]|2[0-4]\d|1\d\d|[1-9]?\d)){3}$/;

export function isIPv4(s: string) {
  return ipv4.test(s.trim());
}

// freeDomain builds 3-81-68-127.sslip.io: the dashed form works with every
// service and keeps the name one label deep.
export function freeDomain(ip: string, service: string) {
  return `${ip.trim().replace(/\./g, "-")}.${service}`;
}

// parseFreeDomain recognizes a saved free domain, so the form reopens on it.
export function parseFreeDomain(domain: string): { service: Kind; ip: string } | null {
  for (const service of freeDomainServices) {
    if (!domain.endsWith(`.${service}`)) continue;
    const ip = domain.slice(0, -service.length - 1).replace(/-/g, ".");
    if (isIPv4(ip)) return { service, ip };
  }
  return null;
}

// DomainForm sets the domain: one the admin owns, or a free one built from
// the server's public IP address.
export function DomainForm({ domain, https, serverIp, save }: {
  domain: string; https: boolean; serverIp?: string;
  save: (domain: string, https: boolean) => Promise<boolean>;
}) {
  const saved = parseFreeDomain(domain);
  const pageHost = typeof window === "undefined" ? "" : window.location.hostname;
  const [kind, setKind] = useState<Kind>(saved?.service ?? (domain ? "own" : serverIp || isIPv4(pageHost) ? "sslip.io" : "own"));
  const [own, setOwn] = useState(saved ? "" : domain);
  const [ip, setIp] = useState(saved?.ip ?? serverIp ?? (isIPv4(pageHost) ? pageHost : ""));
  const [secure, setSecure] = useState(https || !domain);
  const [busy, setBusy] = useState(false);
  const free = kind !== "own";
  const value = free ? (isIPv4(ip) ? freeDomain(ip, kind) : "") : own.trim();
  const input = "rounded-ctl border border-line bg-card p-2";

  return <form className="grid gap-3" onSubmit={async (e) => {
    e.preventDefault();
    if (busy || !value) return;
    setBusy(true);
    try { await save(value, secure); } finally { setBusy(false); }
  }}>
    <label className="grid gap-1">Address
      <select className={input} value={kind} onChange={(e) => setKind(e.target.value as Kind)}>
        <option value="own">My own domain</option>
        {freeDomainServices.map((s) => <option key={s} value={s}>Free domain from {s}</option>)}
      </select>
    </label>
    {free
      ? <label className="grid gap-1">Server's public IP address
          <input className={input} value={ip} onChange={(e) => setIp(e.target.value)} placeholder="203.0.113.10" inputMode="decimal" required />
        </label>
      : <label className="grid gap-1">Domain
          <input className={input} value={own} onChange={(e) => setOwn(e.target.value)} placeholder="files.example.com" required />
        </label>}
    {free && <p className="text-sm text-muted">{value
      ? <>Your address will be <strong>{secure ? "https" : "http"}://{value}</strong>. No DNS setup needed: {kind} points it at {ip.trim()}. These domains are shared, so Let's Encrypt may sometimes refuse a certificate for a while; if HTTPS fails, try another service.</>
      : "Enter the IPv4 address people use to reach this server."}</p>}
    {!free && <p className="text-sm text-muted">Point an A record for the domain at this server{serverIp ? ` (${serverIp})` : ""} first.</p>}
    <label className="grid gap-1">Protocol
      <select className={input} value={secure ? "HTTPS" : "HTTP"} onChange={(e) => setSecure(e.target.value === "HTTPS")}>
        <option>HTTPS</option><option>HTTP</option>
      </select>
    </label>
    <div><Button type="submit" disabled={busy || !value}>Save domain</Button></div>
  </form>;
}
