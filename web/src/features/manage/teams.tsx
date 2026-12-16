import { useQuery } from "@tanstack/react-query";
import { useState } from "react";
import { toast } from "sonner";

import { listBuckets } from "@/api/buckets";
import { queryKeys } from "@/api/client";
import { Action, confirmAction, Form, Loading, Page, Panel, useChange, useResource } from "./common";

type Team = { id: string; name: string; description: string; myRole: string; members: number; buckets: number };
type Detail = Team & { memberList: { id: string; name: string; email?: string; role: string }[]; bucketList: { id: string; name: string; permission: string }[]; inviteCode?: string; requests?: { id: string; user: { name: string; email: string } }[] };

export function TeamsPage() {
  const teams = useResource<{ teams: Team[] }>("/teams");
  const change = useChange();
  return <Page title="Teams">
    <Panel title="Create a team"><Form fields={[{ name: "name", label: "Team name", required: true }, { name: "description", label: "Description" }]} label="Create team" submit={async (v) => !!await change("/teams", "POST", v)} /></Panel>
    <Panel title="Join a team"><Form fields={[{ name: "code", label: "Invite code", required: true }]} label="Request to join" submit={async (v) => !!await change(`/invites/${encodeURIComponent(v.code.trim())}/join`, "POST")} /></Panel>
    <Loading pending={teams.isPending} error={teams.error}>
      {!teams.data?.teams.length ? <p className="text-muted">Create a team or join with an invite code.</p> : teams.data.teams.map((t) => <Panel key={t.id} title={t.name}>
        <p className="text-sm text-muted">{t.myRole} · {t.members} members · {t.buckets} buckets</p>
        <a className="text-accent underline" href={`/teams/${encodeURIComponent(t.id)}`}>Open team</a>
      </Panel>)}
    </Loading>
  </Page>;
}

export function JoinTeamPage({ code }: { code: string }) {
  const path = `/invites/${encodeURIComponent(code)}`;
  const invite = useResource<{ invite: { name: string; owner: string; members: number; status: string } }>(path);
  const change = useChange();
  const [status, setStatus] = useState("");
  const data = invite.data?.invite;
  const current = status || data?.status;
  return <Page title="Join a team"><Loading pending={invite.isPending} error={invite.error}>{data && <Panel title={data.name}>
    <p>Invited by {data.owner} · {data.members} members</p>
    {current === "member" ? <p>You are already a member.</p> : current === "pending" ? <p>Join request pending.</p> :
      <Action onClick={() => void change<{ invite: { status: string } }>(`${path}/join`, "POST").then((r) => {
        if (r) { setStatus(r.invite.status); toast.success("Join request sent"); }
      })}>Request to join</Action>}
    <a className="text-accent underline" href="/teams">View teams</a>
  </Panel>}</Loading></Page>;
}

export function TeamPage({ id }: { id: string }) {
  const team = useResource<{ team: Detail }>(`/teams/${encodeURIComponent(id)}`);
  const buckets = useQuery({ queryKey: queryKeys.buckets, queryFn: listBuckets });
  const change = useChange();
  const [bucket, setBucket] = useState("");
  const t = team.data?.team;
  const manage = t?.myRole === "OWNER" || t?.myRole === "ADMIN";
  const base = `/teams/${encodeURIComponent(id)}`;
  return <Page title={t?.name ?? "Team"}><Loading pending={team.isPending} error={team.error}>{t && <>
    <p>{t.description}</p>
    {manage && <Panel title="Team settings"><Form fields={[{ name: "name", label: "Name", value: t.name, required: true }, { name: "description", label: "Description", value: t.description }]} submit={async (v) => !!await change(base, "PATCH", v)} />
      {t.inviteCode ? <><p>Invite code</p><code className="break-all">{t.inviteCode}</code><a className="block break-all text-accent underline" href={`/join/${encodeURIComponent(t.inviteCode)}`}>Invite link</a></> : <p className="text-muted">Invites are disabled.</p>}
      <div className="flex flex-wrap gap-2"><Action onClick={() => void change(`${base}/invite-code`, "POST")}>Generate invite code</Action>
        {t.inviteCode && <Action onClick={() => void change(`${base}/invite-code`, "DELETE")}>Disable invite</Action>}</div>
    </Panel>}
    <Panel title="Members">{(t.memberList ?? []).map((m) => <div key={m.id} className="flex flex-wrap items-center justify-between gap-2 border-b border-line py-2">
      <span>{m.name} · {m.role}</span>{manage && m.role !== "OWNER" && <div className="flex gap-2">
        <Action onClick={() => void change(`${base}/members/${m.id}`, "PATCH", { role: m.role === "ADMIN" ? "MEMBER" : "ADMIN" })}>{m.role === "ADMIN" ? "Make member" : "Make admin"}</Action>
        <Action danger onClick={() => confirmAction("Remove this member?", () => void change(`${base}/members/${m.id}`, "DELETE"))}>Remove</Action></div>}
    </div>)}
      {manage && <Form fields={[{ name: "email", label: "Member email", type: "email", required: true }, { name: "role", label: "Role", options: ["MEMBER", "ADMIN"], value: "MEMBER" }]} label="Add member" submit={async (v) => !!await change(`${base}/members`, "POST", v)} />}
    </Panel>
    {manage && !!t.requests?.length && <Panel title="Join requests">{t.requests.map((r) => <div key={r.id} className="flex flex-wrap items-center gap-2"><span>{r.user.name}</span>
      <Action onClick={() => void change(`${base}/requests/${r.id}/accept`, "POST")}>Accept</Action>
      <Action onClick={() => void change(`${base}/requests/${r.id}/decline`, "POST")}>Decline</Action></div>)}</Panel>}
    <Panel title="Shared buckets">{(t.bucketList ?? []).map((b) => <div key={b.id} className="flex flex-wrap items-center gap-2"><span>{b.name} · {b.permission}</span>
      {manage && <Action danger onClick={() => confirmAction("Remove this bucket from the team?", () => void change(`${base}/buckets/${b.id}`, "DELETE"))}>Remove</Action>}</div>)}
      {manage && <><label className="grid gap-1">Your bucket<select className="rounded-ctl border border-line bg-card p-2" value={bucket} onChange={(e) => setBucket(e.target.value)}><option value="">Choose a bucket</option>
        {buckets.data?.filter((b) => b.access.role === "owner").map((b) => <option key={b.id} value={b.id}>{b.name}</option>)}</select></label>
        {bucket && <Form key={bucket} fields={[{ name: "permission", label: "Permission", options: ["READ_WRITE", "READ_ONLY", "FULL_ACCESS"], value: "READ_WRITE" }]} label="Share bucket" submit={async (v) => !!await change(`${base}/buckets/${bucket}`, "PUT", v)} />}</>}
    </Panel>
    {t.myRole === "OWNER" ? <Action danger onClick={() => confirmAction("Delete this team?", () => void change(base, "DELETE").then((ok) => { if (ok) window.location.href = "/teams"; }))}>Delete team</Action> :
      <Action danger onClick={() => confirmAction("Leave this team?", () => void change(`${base}/leave`, "POST").then((ok) => { if (ok) window.location.href = "/teams"; }))}>Leave team</Action>}
  </>}</Loading></Page>;
}
