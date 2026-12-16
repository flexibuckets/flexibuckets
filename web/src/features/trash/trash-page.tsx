import { useQuery, useQueryClient } from "@tanstack/react-query";
import { Folder, Loader2, RotateCcw, Trash2 } from "lucide-react";
import { useState } from "react";
import { toast } from "sonner";

import { me } from "@/api/auth";
import { canDeleteFolder, type Access } from "@/api/buckets";
import { ApiError, queryKeys } from "@/api/client";
import { emptyTrash, listAllTrash, purgeItem, restoreItem, type TrashItem } from "@/api/trash";
import type { FailedFile } from "@/api/files";
import { Button } from "@/components/ui/button";
import { Dialog, DialogContent, DialogDescription, DialogFooter, DialogTitle } from "@/components/ui/dialog";
import { reportDeleteFailures } from "@/features/files/delete";
import { FileTypeIcon } from "@/features/files/file-icon";
import { formatBytes, formatRelative } from "@/lib/format";

type Confirmation = { kind: "empty" } | { kind: "purge"; item: TrashItem };

function canAct(access: Access, item: TrashItem, userId: string | undefined): boolean {
  if (item.kind === "folder") return canDeleteFolder(access);
  if (access.permission === "FULL_ACCESS") return true;
  // Trash lists omit uploader IDs. For read-write users, the server lists only items they
  // trashed, which normally requires ownership. The server checks the uploader again on mutation.
  return access.permission === "READ_WRITE" && !!userId && item.trashedBy.id === userId;
}

function retentionDays(item: TrashItem | undefined): number | null {
  if (!item?.purgeAt) return null;
  const days = (Date.parse(item.purgeAt) - Date.parse(item.trashedAt)) / 86_400_000;
  return Number.isFinite(days) && days > 0 ? Math.round(days) : null;
}

function errorMessage(error: unknown): string {
  return error instanceof ApiError ? error.message : "Can't reach the server. Check your connection.";
}

export function TrashPage({ bucketId }: { bucketId: string }) {
  const client = useQueryClient();
  const listing = useQuery({ queryKey: queryKeys.trash(bucketId), queryFn: ({ signal }) => listAllTrash(bucketId, signal) });
  const user = useQuery({ queryKey: queryKeys.me, queryFn: me, staleTime: Infinity });
  const [confirmation, setConfirmation] = useState<Confirmation | null>(null);
  const [pending, setPending] = useState(false);

  async function refresh() {
    await Promise.all([
      client.invalidateQueries({ queryKey: queryKeys.trash(bucketId) }),
      client.invalidateQueries({ queryKey: ["items", bucketId] }),
      client.invalidateQueries({ queryKey: queryKeys.stats }),
      client.invalidateQueries({ queryKey: queryKeys.bucket(bucketId) }),
    ]);
  }

  async function restore(item: TrashItem) {
    setPending(true);
    try {
      const result = await restoreItem(item.kind, item.id);
      toast.success(`Restored ${result.file?.name ?? result.folder?.name ?? item.name}`);
    } catch (error) {
      toast.error(errorMessage(error));
    } finally {
      await refresh();
      setPending(false);
    }
  }

  async function confirm() {
    if (!confirmation || pending) return;
    setPending(true);
    const failed: FailedFile[] = [];
    let status = 200;
    try {
      if (confirmation.kind === "purge") {
        const { item } = confirmation;
        const response = await purgeItem(item.kind, item.id);
        status = response.status;
        failed.push(...response.result.failed);
        if (failed.length === 0) toast.success(`Deleted ${item.name} forever`);
      } else {
        let truncated = true;
        while (truncated) {
          const response = await emptyTrash(bucketId);
          status = Math.max(status, response.status);
          const result = response.result;
          failed.push(...result.failed);
          truncated = result.truncated;
          // Failed objects remain in trash. Avoid looping forever on a batch that made no progress.
          if (truncated && result.deletedFiles + result.deletedFolders === 0) {
            if (result.failed.length === 0) toast.error("Trash could not be emptied. Try again.");
            break;
          }
        }
        if (!truncated && failed.length === 0) toast.success("Trash emptied");
      }
    } catch (error) {
      toast.error(errorMessage(error));
    } finally {
      if (failed.length > 0) {
        const unique = [...new Map(failed.map((file) => [file.id, file])).values()];
        reportDeleteFailures(status, { trashed: true, deletedFiles: 0, deletedFolders: 0, failed: unique });
      }
      setConfirmation(null);
      await refresh();
      setPending(false);
    }
  }

  if (listing.isError) {
    return (
      <div className="grid justify-items-start gap-3 py-6">
        <p role="alert" className="text-sm text-fg2">{errorMessage(listing.error)}</p>
        <Button variant="secondary" onClick={() => void listing.refetch()}>Try again</Button>
      </div>
    );
  }
  if (!listing.data) return <div aria-busy="true" className="h-40" />;

  const { bucket, items } = listing.data;
  const days = retentionDays(items[0]);
  return (
    <div className="grid gap-5">
      <div className="flex flex-wrap items-end justify-between gap-3">
        <div className="grid gap-1.5">
          <h1 className="mt-2.5 font-serif text-[30px] font-medium">Trash</h1>
          <p className="text-sm text-muted">
            {bucket.name}{days !== null ? ` · items are deleted for good after ${days} days` : ""}
          </p>
        </div>
        {canDeleteFolder(bucket.access) && items.length > 0 ? (
          <Button variant="secondary" disabled={pending} onClick={() => setConfirmation({ kind: "empty" })}>
            <Trash2 aria-hidden="true" className="h-4 w-4" /> Empty trash
          </Button>
        ) : null}
      </div>

      {items.length === 0 ? (
        <div className="grid justify-items-center rounded-card border border-dashed border-line px-6 py-14 text-center">
          <p className="font-serif text-[21px] font-medium">Trash is empty</p>
        </div>
      ) : (
        <div className="relative overflow-x-auto rounded-card border border-line bg-card shadow-card">
          <table className="w-full text-left text-sm">
            <thead className="border-b border-line text-[13px] text-muted">
              <tr><th className="px-4 py-3 font-bold">Name</th><th className="px-4 py-3 font-bold">Size</th><th className="px-4 py-3 font-bold">Deleted</th><th className="px-4 py-3"><span className="sr-only">Actions</span></th></tr>
            </thead>
            <tbody>
              {items.map((item) => (
                <tr key={`${item.kind}:${item.id}`} className="border-b border-line last:border-0">
                  <td className="px-4 py-3">
                    <div className="flex items-center gap-3">
                      {item.kind === "folder" ? (
                        <span aria-hidden="true" className="grid h-8 w-8 shrink-0 place-items-center rounded-ctl bg-t1b text-t1"><Folder className="h-4 w-4" /></span>
                      ) : <FileTypeIcon type="" name={item.name} />}
                      <div>
                        <div className="font-bold text-fg">{item.name}</div>
                        <div className="text-[13px] text-muted">from {item.restoreTo.length ? item.restoreTo.map((c) => c.name).join(" › ") : bucket.name}</div>
                      </div>
                    </div>
                  </td>
                  <td className="whitespace-nowrap px-4 py-3 font-mono text-[13px] text-fg2">{formatBytes(item.size)}</td>
                  <td className="whitespace-nowrap px-4 py-3 text-fg2">
                    Deleted {formatRelative(item.trashedAt)}{item.trashedBy.name ? ` by ${item.trashedBy.name}` : ""}
                  </td>
                  <td className="px-4 py-3">
                    {canAct(bucket.access, item, user.data?.id) ? (
                      <div className="flex justify-end gap-1">
                        <Button size="sm" variant="ghost" disabled={pending} aria-label={`Restore ${item.name}`} onClick={() => void restore(item)}>
                          <RotateCcw aria-hidden="true" className="h-4 w-4" /> Restore
                        </Button>
                        <Button size="sm" variant="ghost" disabled={pending} aria-label={`Delete forever ${item.name}`} onClick={() => setConfirmation({ kind: "purge", item })}>
                          Delete forever
                        </Button>
                      </div>
                    ) : null}
                  </td>
                </tr>
              ))}
            </tbody>
          </table>
        </div>
      )}

      <Dialog open={confirmation !== null} onOpenChange={(open) => { if (!open && !pending) setConfirmation(null); }}>
        <DialogContent>
          <DialogTitle>{confirmation?.kind === "empty" ? "Empty trash?" : "Delete forever?"}</DialogTitle>
          <DialogDescription>
            {confirmation?.kind === "empty"
              ? `Permanently delete ${items.length} ${items.length === 1 ? "item" : "items"} from this trash? This can't be undone.`
              : `Permanently delete ${confirmation?.kind === "purge" ? confirmation.item.name : "this item"}? This can't be undone.`}
          </DialogDescription>
          <DialogFooter>
            <Button variant="secondary" disabled={pending} onClick={() => setConfirmation(null)}>Cancel</Button>
            <Button variant="danger" disabled={pending} onClick={() => void confirm()}>
              {pending ? <Loader2 aria-hidden="true" className="h-4 w-4 animate-spin" /> : null}
              {confirmation?.kind === "empty" ? "Empty trash" : "Delete forever"}
            </Button>
          </DialogFooter>
        </DialogContent>
      </Dialog>
    </div>
  );
}
