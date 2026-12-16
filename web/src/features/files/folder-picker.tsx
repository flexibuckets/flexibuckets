import { useQuery } from "@tanstack/react-query";
import { ChevronRight, Folder, FolderPlus, Loader2 } from "lucide-react";
import { useState } from "react";

import { listItems } from "@/api/files";
import { Button } from "@/components/ui/button";
import { NewFolderDialog } from "./new-folder-dialog";

type Props = {
  bucketId: string;
  initialFolderId: string | null;
  /** Folders being moved: they and everything inside them can't be picked. */
  excludeIds?: string[];
  /** Where the items are now; picking it would be a no-op, so it can't be picked either. */
  sourceFolderId?: string | null;
  pickLabel?: string;
  pending?: boolean;
  onPick: (folderId: string | null) => void;
};

/** Browses folders lazily, one level at a time. `onPick(null)` means the bucket root. */
export function FolderPicker({
  bucketId,
  initialFolderId,
  excludeIds = [],
  sourceFolderId,
  pickLabel = "Move here",
  pending = false,
  onPick,
}: Props) {
  const [current, setCurrent] = useState<string | null>(initialFolderId);
  const [creating, setCreating] = useState(false);
  // The key extends items(bucketId, folderId), so creating a folder refreshes this view too.
  const listing = useQuery({
    queryKey: ["items", bucketId, current, "folders"],
    queryFn: ({ signal }) => listItems(bucketId, { folderId: current, limit: 1, signal }),
  });

  const path = listing.data?.path ?? [];
  const inExcluded = path.some((c) => excludeIds.includes(c.id));
  const atSource = sourceFolderId !== undefined && current === sourceFolderId;
  const bucketName = listing.data?.bucket.name ?? "Bucket";

  return (
    <div className="grid gap-3">
      <nav aria-label="Folder path" className="flex flex-wrap items-center gap-1 text-[13.5px]">
        <button type="button" className="font-bold text-accent hover:underline" onClick={() => setCurrent(null)}>
          {bucketName}
        </button>
        {path.map((c) => (
          <span key={c.id} className="flex items-center gap-1">
            <ChevronRight aria-hidden="true" className="h-3.5 w-3.5 text-muted" />
            <button type="button" className="font-bold text-accent hover:underline" onClick={() => setCurrent(c.id)}>
              {c.name}
            </button>
          </span>
        ))}
      </nav>

      <ul className="grid max-h-64 gap-0.5 overflow-y-auto rounded-ctl border border-line p-1">
        {listing.isPending ? (
          <li aria-busy="true" className="grid place-items-center py-6 text-muted">
            <Loader2 aria-hidden="true" className="h-4 w-4 animate-spin" />
          </li>
        ) : listing.isError ? (
          <li role="alert" className="px-2.5 py-3 text-sm text-fg2">
            Can't load this folder.
          </li>
        ) : listing.data.folders.length === 0 ? (
          <li className="px-2.5 py-3 text-sm text-muted">No folders here</li>
        ) : (
          listing.data.folders.map((f) => (
            <li key={f.id}>
              <button
                type="button"
                disabled={excludeIds.includes(f.id)}
                onClick={() => setCurrent(f.id)}
                className="flex w-full items-center gap-2.5 rounded-ctl px-2.5 py-2 text-left text-sm text-fg hover:bg-fill-hover disabled:pointer-events-none disabled:opacity-50 focus-visible:outline-2 focus-visible:outline-accent"
              >
                <Folder aria-hidden="true" className="h-4 w-4 shrink-0 text-fg2" />
                <span className="truncate">{f.name}</span>
              </button>
            </li>
          ))
        )}
      </ul>

      <div className="flex flex-wrap items-center justify-between gap-2.5">
        <Button type="button" variant="ghost" size="sm" onClick={() => setCreating(true)}>
          <FolderPlus aria-hidden="true" className="h-4 w-4" />
          New folder here
        </Button>
        <Button type="button" disabled={pending || inExcluded || atSource || listing.isPending} onClick={() => onPick(current)}>
          {pending ? <Loader2 aria-hidden="true" className="h-4 w-4 animate-spin" /> : null}
          {pickLabel}
        </Button>
      </div>
      <NewFolderDialog bucketId={bucketId} parentId={current} open={creating} onOpenChange={setCreating} />
    </div>
  );
}
