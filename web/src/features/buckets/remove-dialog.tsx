import { useQueryClient } from "@tanstack/react-query";
import { useNavigate } from "@tanstack/react-router";
import { Loader2 } from "lucide-react";
import { useState } from "react";
import { toast } from "sonner";

import { deleteBucket, type Bucket } from "@/api/buckets";
import { ApiError, queryKeys } from "@/api/client";
import { useCurrentBucketId } from "./use-current-bucket";
import { Button } from "@/components/ui/button";
import { Dialog, DialogContent, DialogDescription, DialogFooter, DialogTitle } from "@/components/ui/dialog";

type Props = { bucket: Bucket; open: boolean; onOpenChange: (open: boolean) => void };

export function RemoveBucketDialog({ bucket, open, onOpenChange }: Props) {
  const queryClient = useQueryClient();
  const navigate = useNavigate();
  const currentBucketId = useCurrentBucketId();
  const [pending, setPending] = useState(false);
  const [error, setError] = useState<string | null>(null);

  async function remove() {
    setPending(true);
    setError(null);
    try {
      await deleteBucket(bucket.id);
      toast.success(`Removed ${bucket.name}`);
      void queryClient.invalidateQueries({ queryKey: queryKeys.stats });
      queryClient.removeQueries({ queryKey: queryKeys.bucket(bucket.id) });
      // Await the refetch: the home route reads the cached list to pick where to land.
      await queryClient.invalidateQueries({ queryKey: queryKeys.buckets });
      onOpenChange(false);
      if (currentBucketId === bucket.id) await navigate({ to: "/" });
    } catch (e) {
      setError(e instanceof ApiError ? e.message : "Can't reach the server. Check your connection.");
    } finally {
      setPending(false);
    }
  }

  return (
    <Dialog open={open} onOpenChange={(o) => (pending ? undefined : onOpenChange(o))}>
      <DialogContent>
        <DialogTitle>Remove {bucket.name}?</DialogTitle>
        <DialogDescription>Files stay in your bucket. FlexiBuckets only forgets this connection.</DialogDescription>
        {error ? (
          <p role="alert" className="text-[13px] text-danger">
            {error}
          </p>
        ) : null}
        <DialogFooter>
          <Button variant="secondary" disabled={pending} onClick={() => onOpenChange(false)}>
            Cancel
          </Button>
          <Button variant="danger" disabled={pending} onClick={() => void remove()}>
            {pending ? <Loader2 aria-hidden="true" className="h-4 w-4 animate-spin" /> : null}
            Remove bucket
          </Button>
        </DialogFooter>
      </DialogContent>
    </Dialog>
  );
}
