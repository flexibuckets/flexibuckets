import { useQueryClient } from "@tanstack/react-query";
import { Loader2 } from "lucide-react";
import { useState } from "react";
import { toast } from "sonner";

import { updateBucket, type Bucket, type BucketPatch } from "@/api/buckets";
import { ApiError, queryKeys } from "@/api/client";
import { Button } from "@/components/ui/button";
import { Dialog, DialogContent, DialogFooter, DialogTitle } from "@/components/ui/dialog";
import { BucketForm, type BucketFormValues } from "./bucket-form";

type Props = { bucket: Bucket; open: boolean; onOpenChange: (open: boolean) => void };

export function EditBucketDialog({ bucket, open, onOpenChange }: Props) {
  return (
    <Dialog open={open} onOpenChange={onOpenChange}>
      <DialogContent aria-describedby={undefined}>
        <EditBody bucket={bucket} onDone={() => onOpenChange(false)} />
      </DialogContent>
    </Dialog>
  );
}

/** Only fields that differ from the saved bucket go out; blank key fields mean keep. */
function changes(bucket: Bucket, v: BucketFormValues): BucketPatch {
  const patch: BucketPatch = {};
  if (v.provider !== (bucket.provider ?? "")) patch.provider = v.provider;
  if (v.endpoint.trim() !== bucket.endpoint) patch.endpoint = v.endpoint.trim();
  if (v.region.trim() !== bucket.region) patch.region = v.region.trim();
  if (v.accessKey.trim()) patch.accessKey = v.accessKey.trim();
  if (v.secretKey) patch.secretKey = v.secretKey;
  return patch;
}

function EditBody({ bucket, onDone }: { bucket: Bucket; onDone: () => void }) {
  const queryClient = useQueryClient();
  const [values, setValues] = useState<BucketFormValues>({
    provider: bucket.provider ?? "",
    bucket: bucket.bucket,
    endpoint: bucket.endpoint,
    region: bucket.region,
    accessKey: "",
    secretKey: "",
  });
  const [pending, setPending] = useState(false);
  const [error, setError] = useState<string | null>(null);

  async function save() {
    setPending(true);
    setError(null);
    try {
      await updateBucket(bucket.id, changes(bucket, values));
      toast.success(`Saved ${bucket.name}`);
      await Promise.all([
        queryClient.invalidateQueries({ queryKey: queryKeys.buckets }),
        queryClient.invalidateQueries({ queryKey: queryKeys.bucket(bucket.id) }),
      ]);
      onDone();
    } catch (e) {
      setError(e instanceof ApiError ? e.message : "Can't reach the server. Check your connection.");
    } finally {
      setPending(false);
    }
  }

  return (
    <form
      className="grid gap-4"
      onSubmit={(e) => {
        e.preventDefault();
        if (!pending) void save();
      }}
    >
      <DialogTitle>Edit {bucket.name}</DialogTitle>
      <BucketForm mode="edit" value={values} onChange={(p) => setValues((v) => ({ ...v, ...p }))} disabled={pending} />
      {error ? (
        <p role="alert" className="text-[13px] text-danger">
          {error}
        </p>
      ) : null}
      <DialogFooter>
        <Button type="button" variant="secondary" disabled={pending} onClick={onDone}>
          Cancel
        </Button>
        <Button type="submit" disabled={pending}>
          {pending ? <Loader2 aria-hidden="true" className="h-4 w-4 animate-spin" /> : null}
          Save
        </Button>
      </DialogFooter>
    </form>
  );
}
