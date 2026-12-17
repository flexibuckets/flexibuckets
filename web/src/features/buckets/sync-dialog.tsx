import { useQueryClient } from "@tanstack/react-query";
import { Loader2, RefreshCw } from "lucide-react";
import { useEffect, useRef, useState } from "react";
import { toast } from "sonner";

import { importBucket, type Bucket } from "@/api/buckets";
import { ApiError, queryKeys } from "@/api/client";
import { Button } from "@/components/ui/button";
import { Dialog, DialogContent, DialogDescription, DialogFooter, DialogTitle } from "@/components/ui/dialog";

function counts(files: number, folders: number) {
  return `${files.toLocaleString()} file${files === 1 ? "" : "s"} and ${folders.toLocaleString()} folder${folders === 1 ? "" : "s"}`;
}

export function SyncBucketDialog({ bucket, onClose }: { bucket: Bucket; onClose: () => void }) {
  const client = useQueryClient();
  const request = useRef<AbortController | null>(null);
  const [progress, setProgress] = useState<string | null>(null);
  const [error, setError] = useState<string | null>(null);
  const pending = progress !== null;

  useEffect(() => () => request.current?.abort(), []);

  function close() {
    request.current?.abort();
    onClose();
  }

  async function sync() {
    if (request.current) return;
    const controller = new AbortController();
    request.current = controller;
    setError(null);
    setProgress("Looking for files and folders…");
    let files = 0;
    let folders = 0;
    try {
      while (!controller.signal.aborted) {
        const report = await importBucket(bucket.id, controller.signal);
        files += report.importedFiles;
        folders += report.importedFolders;
        if (!report.truncated) break;
        // A timed-out scan can return no new entries. Don't retry it forever.
        if (!report.importedFiles && !report.importedFolders) {
          setError("The scan stopped before reaching the end. Try again to continue.");
          return;
        }
        setProgress(`Added ${counts(files, folders)}. Scanning for more…`);
      }
      if (!controller.signal.aborted) {
        toast.success(files || folders ? `Added ${counts(files, folders)} to ${bucket.name}` : `${bucket.name} is up to date`);
        onClose();
      }
    } catch (e) {
      if (!controller.signal.aborted) {
        setError(e instanceof ApiError ? e.message : "Can't reach the server. Check your connection and try again.");
      }
    } finally {
      request.current = null;
      setProgress(null);
      // An initial listing started before the import can still be in flight.
      // Cancel it before refetching, even if only some batches completed.
      for (const queryKey of [["items", bucket.id], ["search", bucket.id], queryKeys.bucket(bucket.id), queryKeys.stats]) {
        void client.cancelQueries({ queryKey });
        void client.invalidateQueries({ queryKey });
      }
    }
  }

  return (
    <Dialog open onOpenChange={(open) => { if (!open) close(); }}>
      <DialogContent>
        <DialogTitle className="break-words">Sync {bucket.name}?</DialogTitle>
        <DialogDescription className="text-fg2">
          {bucket.hasObjects ? "This bucket already contains items. " : ""}
          Add existing files and folders to FlexiBuckets so you can browse and manage them here.
          Files stay in your bucket. Sync skips items already in FlexiBuckets.
        </DialogDescription>
        {pending ? (
          <p role="status" className="text-sm text-fg2">{progress}</p>
        ) : error ? (
          <p role="alert" className="text-sm text-danger">{error} Completed batches are saved.</p>
        ) : (
          <p className="text-sm text-muted">You can sync later from the bucket’s sidebar menu.</p>
        )}
        <DialogFooter>
          <Button variant="secondary" onClick={close}>{pending ? "Stop sync" : "Not now"}</Button>
          <Button disabled={pending} onClick={() => void sync()}>
            {pending ? <Loader2 aria-hidden="true" className="h-4 w-4 animate-spin" /> : <RefreshCw aria-hidden="true" className="h-4 w-4" />}
            {pending ? "Syncing…" : error ? "Try again" : "Sync bucket"}
          </Button>
        </DialogFooter>
      </DialogContent>
    </Dialog>
  );
}
