import { useQueryClient } from "@tanstack/react-query";
import { useNavigate } from "@tanstack/react-router";
import { Loader2 } from "lucide-react";
import { useState } from "react";
import { toast } from "sonner";

import {
  applyCors,
  createBucket,
  NO_CORS_PROVIDERS,
  verifyBucket,
  type Bucket,
  type BucketInput,
  type CORSResult,
} from "@/api/buckets";
import { ApiError, queryKeys } from "@/api/client";
import { Button } from "@/components/ui/button";
import { Dialog, DialogContent, DialogDescription, DialogFooter, DialogTitle } from "@/components/ui/dialog";
import { BucketForm, emptyBucketForm, type BucketFormValues } from "./bucket-form";
import { CorsHelp } from "./cors-help";

const NETWORK_ERROR = "Can't reach the server. Check your connection.";

function message(e: unknown): string {
  return e instanceof ApiError ? e.message : NETWORK_ERROR;
}

function toInput(v: BucketFormValues): BucketInput {
  const input: BucketInput = {
    bucket: v.bucket.trim(),
    endpoint: v.endpoint.trim(),
    provider: v.provider,
    accessKey: v.accessKey.trim(),
    secretKey: v.secretKey,
  };
  if (v.region.trim()) input.region = v.region.trim();
  return input;
}

type Props = { open: boolean; onOpenChange: (open: boolean) => void; onSync: (bucket: Bucket) => void };

export function ConnectBucketDialog({ open, onOpenChange, onSync }: Props) {
  const [locked, setLocked] = useState(false);
  return (
    <Dialog open={open} onOpenChange={(next) => { if (next || !locked) onOpenChange(next); }}>
      <DialogContent aria-describedby={undefined}>
        {/* Mounted only while open, so every opening starts with an empty form. */}
        <ConnectBody onLock={setLocked} onDone={(bucket) => {
          setLocked(false);
          if (bucket.hasObjects) onSync(bucket);
          else onOpenChange(false);
        }} />
      </DialogContent>
    </Dialog>
  );
}

function ConnectBody({ onDone, onLock }: { onDone: (bucket: Bucket) => void; onLock: (locked: boolean) => void }) {
  const queryClient = useQueryClient();
  const navigate = useNavigate();
  const [values, setValues] = useState<BucketFormValues>(emptyBucketForm);
  const [pending, setPending] = useState<"check" | "connect" | null>(null);
  const [checked, setChecked] = useState(false);
  const [error, setError] = useState<string | null>(null);
  const [needsCors, setNeedsCors] = useState<{ bucket: Bucket; cors: CORSResult } | null>(null);

  function change(patch: Partial<BucketFormValues>) {
    setValues((v) => ({ ...v, ...patch }));
    setChecked(false);
  }

  async function check() {
    setPending("check");
    setError(null);
    setChecked(false);
    try {
      await verifyBucket(toInput(values));
      setChecked(true);
    } catch (e) {
      setError(message(e));
    } finally {
      setPending(null);
    }
  }

  async function connect() {
    setPending("connect");
    onLock(true);
    let needsAttention = false;
    setError(null);
    try {
      const { bucket, cors } = await createBucket(toInput(values));
      toast.success(`Connected ${bucket.name}`);
      void queryClient.invalidateQueries({ queryKey: queryKeys.stats });
      await queryClient.invalidateQueries({ queryKey: queryKeys.buckets });
      await navigate({ to: "/b/$bucketId", params: { bucketId: bucket.id } });
      if (cors.applied) onDone(bucket);
      else { needsAttention = true; setNeedsCors({ bucket, cors }); }
    } catch (e) {
      setError(message(e));
    } finally {
      if (!needsAttention) onLock(false);
      setPending(null);
    }
  }

  if (needsCors) return <CorsStep {...needsCors} onDone={() => onDone(needsCors.bucket)} />;

  return (
    <form
      className="grid gap-4"
      onSubmit={(e) => {
        e.preventDefault();
        if (!pending) void connect();
      }}
    >
      <DialogTitle>Connect a bucket</DialogTitle>
      <BucketForm mode="connect" value={values} onChange={change} disabled={pending !== null} />
      {error ? (
        <p role="alert" className="text-[13px] text-danger">
          {error}
        </p>
      ) : null}
      {checked ? <p className="text-[13px] font-bold text-accent">✓ Connection works</p> : null}
      <DialogFooter>
        <Button type="button" variant="secondary" disabled={pending !== null} onClick={() => void check()}>
          {pending === "check" ? <Loader2 aria-hidden="true" className="h-4 w-4 animate-spin" /> : null}
          Check connection
        </Button>
        <Button type="submit" disabled={pending !== null}>
          {pending === "connect" ? <Loader2 aria-hidden="true" className="h-4 w-4 animate-spin" /> : null}
          Connect
        </Button>
      </DialogFooter>
    </form>
  );
}

/** Shown after connecting when the server could not set up CORS for the bucket. */
function CorsStep({ bucket, cors, onDone }: { bucket: Bucket; cors: CORSResult; onDone: () => void }) {
  const [pending, setPending] = useState(false);
  const [error, setError] = useState<string | null>(null);

  async function allow() {
    setPending(true);
    setError(null);
    try {
      const result = await applyCors(bucket.id);
      if (result.applied) {
        toast.success("Uploads allowed");
        onDone();
      } else {
        setError(result.reason ?? "Couldn't allow uploads.");
      }
    } catch (e) {
      setError(message(e));
    } finally {
      setPending(false);
    }
  }

  const noApi = bucket.provider !== undefined && NO_CORS_PROVIDERS.includes(bucket.provider);
  return (
    <div className="grid gap-4">
      <DialogTitle>Connected {bucket.name}</DialogTitle>
      <DialogDescription>This bucket doesn't allow uploads from this address.</DialogDescription>
      {noApi ? (
        <CorsHelp provider={bucket.provider} />
      ) : (
        <p className="text-sm text-fg2">{cors.reason}</p>
      )}
      {error ? (
        <p role="alert" className="text-[13px] text-danger">
          {error}
        </p>
      ) : null}
      <DialogFooter>
        {noApi ? null : (
          <Button type="button" disabled={pending} onClick={() => void allow()}>
            {pending ? <Loader2 aria-hidden="true" className="h-4 w-4 animate-spin" /> : null}
            Allow uploads
          </Button>
        )}
        <Button type="button" variant="secondary" onClick={onDone}>
          Done
        </Button>
      </DialogFooter>
    </div>
  );
}
