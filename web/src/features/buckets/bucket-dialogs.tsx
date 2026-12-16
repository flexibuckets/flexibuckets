import { createContext, useContext, useMemo, useState, type ReactNode } from "react";

import type { Bucket } from "@/api/buckets";
import { ConnectBucketDialog } from "./connect-dialog";
import { EditBucketDialog } from "./edit-dialog";
import { RemoveBucketDialog } from "./remove-dialog";

type Open = { kind: "connect" } | { kind: "edit"; bucket: Bucket } | { kind: "remove"; bucket: Bucket };

type Actions = {
  openConnect: () => void;
  openEdit: (bucket: Bucket) => void;
  openRemove: (bucket: Bucket) => void;
};

const Ctx = createContext<Actions | null>(null);

/**
 * Hosts the bucket dialogs once, above the sidebar (which renders twice: fixed and in the mobile menu)
 * and the pages, so any of them can open one and it survives the mobile menu closing.
 */
export function BucketDialogsProvider({ children }: { children: ReactNode }) {
  const [open, setOpen] = useState<Open | null>(null);
  const actions = useMemo<Actions>(
    () => ({
      openConnect: () => setOpen({ kind: "connect" }),
      openEdit: (bucket) => setOpen({ kind: "edit", bucket }),
      openRemove: (bucket) => setOpen({ kind: "remove", bucket }),
    }),
    [],
  );
  const close = (o: boolean) => {
    if (!o) setOpen(null);
  };
  return (
    <Ctx.Provider value={actions}>
      {children}
      <ConnectBucketDialog open={open?.kind === "connect"} onOpenChange={close} />
      {open?.kind === "edit" ? <EditBucketDialog bucket={open.bucket} open onOpenChange={close} /> : null}
      {open?.kind === "remove" ? <RemoveBucketDialog bucket={open.bucket} open onOpenChange={close} /> : null}
    </Ctx.Provider>
  );
}

export function useBucketDialogs(): Actions {
  const ctx = useContext(Ctx);
  if (!ctx) throw new Error("useBucketDialogs must be used inside BucketDialogsProvider");
  return ctx;
}
