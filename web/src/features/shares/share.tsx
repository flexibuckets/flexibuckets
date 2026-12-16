import { useQuery, useQueryClient } from "@tanstack/react-query";
import { Share2 } from "lucide-react";
import { useState } from "react";
import { toast } from "sonner";

import { api, ApiError } from "@/api/client";
import { Button } from "@/components/ui/button";
import { Dialog, DialogContent, DialogFooter, DialogTitle } from "@/components/ui/dialog";
import { Field } from "@/components/ui/field";
import { Input } from "@/components/ui/input";

export type Share = { token: string; url: string; kind: "file" | "folder"; itemId: string; name: string; bucketId: string; expiresAt: string | null; expired: boolean };
const endpoint = (kind: Share["kind"], id: string) => `/${kind}s/${encodeURIComponent(id)}/share`;

export function ShareDialog({ kind, id, name, hasShare, close }: { kind: Share["kind"]; id: string; name: string; hasShare?: boolean; close: () => void }) {
  const qc = useQueryClient();
  const key = ["share", kind, id];
  const [expiry, setExpiry] = useState<string | undefined>();
  const [pending, setPending] = useState(false);
  const share = useQuery<Share | null>({ queryKey: key, retry: false, enabled: hasShare !== false, initialData: hasShare === false ? null : undefined, queryFn: async () => {
    try { return (await api<{ share: Share }>(endpoint(kind, id))).share; }
    catch (e) { if (e instanceof ApiError && e.status === 404) return null; throw e; }
  } });
  async function save(remove = false) {
    setPending(true);
    try {
      const result = remove ? (await api(endpoint(kind, id), { method: "DELETE" }), null) :
        (await api<{ share: Share }>(endpoint(kind, id), { method: "PUT", body: expiry === undefined ? {} : { expiresAt: expiry ? new Date(expiry).toISOString() : null } })).share;
      qc.setQueryData(key, result);
      void qc.invalidateQueries({ queryKey: ["shares"] });
      void qc.invalidateQueries({ queryKey: ["items"] });
      void qc.invalidateQueries({ queryKey: ["search"] });
      setExpiry(undefined);
      toast.success(remove ? "Sharing stopped" : "Share link saved");
    } catch (e) { toast.error(e instanceof Error ? e.message : "Couldn't update sharing"); }
    finally { setPending(false); }
  }
  async function copy() {
    try { await navigator.clipboard.writeText(share.data!.url); toast.success("Link copied"); }
    catch { toast.error("Select and copy the link below"); }
  }
  const current = share.data;
  const local = current?.expiresAt ? new Date(new Date(current.expiresAt).getTime() - new Date().getTimezoneOffset() * 60000).toISOString().slice(0, 16) : "";
  return <Dialog open onOpenChange={(v) => !v && close()}><DialogContent aria-describedby={undefined}>
    <DialogTitle>Share {name}</DialogTitle>
    {share.isPending ? <p>Loading link…</p> : share.isError ? <p role="alert">Couldn't load the share link.</p> : <>
      {current && <><Field label="Share link"><Input readOnly value={current.url} onFocus={(e) => e.target.select()} /></Field>
        <Button variant="secondary" onClick={() => void copy()}>Copy link</Button></>}
      <Field label="Expires (optional)"><Input type="datetime-local" value={expiry ?? local} onChange={(e) => setExpiry(e.target.value)} /></Field>
      <DialogFooter>
        {current && <Button variant="secondary" disabled={pending} onClick={() => void save(true)}>Stop sharing</Button>}
        <Button disabled={pending} onClick={() => void save()}><Share2 className="h-4 w-4" />{current ? "Save" : "Create link"}</Button>
      </DialogFooter>
    </>}
  </DialogContent></Dialog>;
}

export function SharedPage() {
  const qc = useQueryClient();
  const shares = useQuery({ queryKey: ["shares"], queryFn: async () => (await api<{ shares: Share[] }>("/shares")).shares });
  const [editing, setEditing] = useState<Share | null>(null);
  return <><h1 className="my-2.5 font-serif text-[30px]">Shared links</h1>
    {shares.isPending ? <p>Loading…</p> : shares.isError ? <p role="alert">Couldn't load shared links.</p> : !shares.data.length ? <p className="text-muted">Share a file or folder from its actions menu to create a link.</p> :
      <ul className="divide-y divide-line rounded-card border border-line bg-card">{shares.data.map((s) => <li key={s.token} className="flex items-center justify-between gap-3 p-4">
        <div><p className="font-bold">{s.name}</p><p className="text-sm text-muted">{s.expired ? "Expired" : s.kind}</p></div>
        <Button variant="secondary" onClick={() => setEditing(s)}>Manage link</Button>
      </li>)}</ul>}
    {editing && <ShareDialog kind={editing.kind} id={editing.itemId} name={editing.name} close={() => { setEditing(null); void qc.invalidateQueries({ queryKey: ["shares"] }); }} />}
  </>;
}
