import { useQuery, useQueryClient } from "@tanstack/react-query";
import { useState, type ReactNode } from "react";
import { toast } from "sonner";

import { api } from "@/api/client";
import { Button } from "@/components/ui/button";
import { Field } from "@/components/ui/field";
import { Input } from "@/components/ui/input";

export function useResource<T>(path: string) {
  return useQuery({ queryKey: ["manage", path], queryFn: () => api<T>(path), retry: false });
}

export function useChange() {
  const qc = useQueryClient();
  return async <T,>(path: string, method: string, body?: unknown): Promise<T | undefined> => {
    try {
      const result = await api<T>(path, { method, body });
      void qc.invalidateQueries({ queryKey: ["manage"] });
      return result ?? (true as T);
    } catch (e) { toast.error(e instanceof Error ? e.message : "Request failed"); return undefined; }
  };
}

export function Page({ title, children }: { title: string; children: ReactNode }) {
  return <section className="space-y-4"><h1 className="my-2.5 font-serif text-[30px]">{title}</h1>{children}</section>;
}

export function Panel({ title, children }: { title: string; children: ReactNode }) {
  return <section className="space-y-3 rounded-card border border-line bg-card p-4 sm:p-6"><h2 className="font-serif text-xl">{title}</h2>{children}</section>;
}

export function Loading({ pending, error, children }: { pending: boolean; error: unknown; children: ReactNode }) {
  if (pending) return <p>Loading…</p>;
  if (error) return <p role="alert" className="text-fg2">{error instanceof Error ? error.message : "Couldn't load this page"}</p>;
  return children;
}

export function Action({ children, onClick, danger = false }: { children: ReactNode; onClick: () => void; danger?: boolean }) {
  return <Button variant={danger ? "danger" : "secondary"} onClick={onClick}>{children}</Button>;
}

export function confirmAction(message: string, action: () => void) {
  if (window.confirm(message)) action();
}

export type FormField = { name: string; label: string; type?: string; options?: string[]; value?: string; required?: boolean };
export function Form({ fields, submit, label = "Save" }: { fields: FormField[]; submit: (values: Record<string, string>) => Promise<boolean>; label?: string }) {
  const [values, setValues] = useState<Record<string, string>>(() => Object.fromEntries(fields.map((f) => [f.name, f.value ?? ""])));
  const [busy, setBusy] = useState(false);
  return <form className="grid gap-3" onSubmit={async (e) => {
    e.preventDefault();
    if (busy) return;
    setBusy(true);
    try { if (await submit(values)) setValues(Object.fromEntries(fields.map((f) => [f.name, f.type === "password" ? "" : f.value ?? ""]))); }
    finally { setBusy(false); }
  }}>
    {fields.map((f) => <Field key={f.name} label={f.label}>
      {f.options ? <select className="rounded-ctl border border-line bg-card p-2 text-fg" value={values[f.name]} onChange={(e) => setValues({ ...values, [f.name]: e.target.value })}>
        {f.options.map((o) => <option key={o}>{o}</option>)}
      </select> : <Input type={f.type ?? "text"} required={f.required} value={values[f.name]} onChange={(e) => setValues({ ...values, [f.name]: e.target.value })} />}
    </Field>)}
    <Button className="justify-self-start" type="submit" disabled={busy}>{label}</Button>
  </form>;
}

export function Secret({ value, close }: { value: string; close: () => void }) {
  return <div role="alert" className="space-y-2 rounded-card border border-line bg-fill-hover p-3">
    <p>Copy this secret now. It will only be shown once.</p><Input readOnly value={value} onFocus={(e) => e.target.select()} />
    <Action onClick={close}>Done</Action>
  </div>;
}
