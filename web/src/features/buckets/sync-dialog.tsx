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

function dates(n: number) {
  return `the original date${n === 1 ? "" : "s"} of ${n.toLocaleString()} file${n === 1 ? "" : "s"}`;
}

/** The toast after a sync: what was added and which dates were restored. */
export function syncSummary(name: string, files: number, folders: number, retimed: number) {
  const added = files || folders;
  if (added && retimed) return `Added ${counts(files, folders)} to ${name} and restored ${dates(retimed)}`;
  if (added) return `Added ${counts(files, folders)} to ${name}`;
  if (retimed) return `Restored ${dates(retimed)} in ${name}`;
  return `${name} is up to date`;
}

/**
 * Adds the bucket's existing objects to FlexiBuckets. `resync` is for a bucket
 * connected before: syncing again also gives files from earlier syncs, which
 * were dated when they were synced, their date in storage.
 */
export function SyncBucketDialog({ bucket, resync = false, onClose }: { bucket: Bucket; resync?: boolean; onClose: () => void }) {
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
    let retimed = 0;
    try {
      while (!controller.signal.aborted) {
        const report = await importBucket(bucket.id, controller.signal);
        files += report.importedFiles;
        folders += report.importedFolders;
        retimed += report.retimedFiles ?? 0;
        if (!report.truncated) break;
        // A timed-out scan can return no new entries. Don't retry it forever.
        if (!report.importedFiles && !report.importedFolders && !report.retimedFiles) {
          setError("The scan stopped before reaching the end. Try again to continue.");
          return;
        }
        setProgress(`Added ${counts(files, folders)}${retimed ? ` and restored ${dates(retimed)}` : ""}. Scanning for more…`);
      }
      if (!controller.signal.aborted) {
        toast.success(syncSummary(bucket.name, files, folders, retimed));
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
        <DialogTitle className="break-words">{resync ? "Resync" : "Sync"} {bucket.name}?</DialogTitle>
        {resync ? (
          <DialogDescription className="text-fg2">
            Add files and folders that are in the bucket but not yet in FlexiBuckets. Files added by an earlier sync
            get back their original date from the bucket, so sorting by Modified shows when they were really added.
            Files stay in your bucket, and files uploaded or renamed in FlexiBuckets keep their dates.
          </DialogDescription>
        ) : (
          <DialogDescription className="text-fg2">
            {bucket.hasObjects ? "This bucket already contains items. " : ""}
            Add existing files and folders to FlexiBuckets so you can browse and manage them here. They keep their
            original dates from the bucket. Files stay in your bucket. Sync skips items already in FlexiBuckets.
          </DialogDescription>
        )}
        {pending ? (
          <p role="status" className="text-sm text-fg2">{progress}</p>
        ) : error ? (
          <p role="alert" className="text-sm text-danger">{error} Completed batches are saved.</p>
        ) : (
          resync ? null : <p className="text-sm text-muted">You can sync later with Resync bucket in the bucket’s sidebar menu.</p>
        )}
        <DialogFooter>
          <Button variant="secondary" onClick={close}>{pending ? "Stop sync" : "Not now"}</Button>
          <Button disabled={pending} onClick={() => void sync()}>
            {pending ? <Loader2 aria-hidden="true" className="h-4 w-4 animate-spin" /> : <RefreshCw aria-hidden="true" className="h-4 w-4" />}
            {pending ? "Syncing…" : error ? "Try again" : resync ? "Resync bucket" : "Sync bucket"}
          </Button>
        </DialogFooter>
      </DialogContent>
    </Dialog>
  );
}
