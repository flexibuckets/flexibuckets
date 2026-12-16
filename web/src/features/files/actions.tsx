import { useQuery, useQueryClient } from "@tanstack/react-query";
import { Download, FolderInput, Trash2, X } from "lucide-react";
import { useState } from "react";
import { toast } from "sonner";

import { me } from "@/api/auth";
import { canDeleteFile, canDeleteFolder, canWrite } from "@/api/buckets";
import { ApiError, queryKeys } from "@/api/client";
import {
  downloadUrl,
  moveFile,
  moveFolder,
  renameFile,
  renameFolder,
  zipUrl,
  type FileItem,
  type FolderItem,
} from "@/api/files";
import { Button } from "@/components/ui/button";
import { useBucketAccess } from "@/features/buckets/use-current-bucket";
import { trashItems, type TrashTarget } from "./delete";
import { MoveDialog } from "./move-dialog";
import { takenMessage } from "./rename-dialog";
import { fileKey, folderKey, type Selection } from "./selection";

export type Item = { kind: "file"; file: FileItem } | { kind: "folder"; folder: FolderItem };

export const itemId = (i: Item) => (i.kind === "file" ? i.file.id : i.folder.id);
export const itemName = (i: Item) => (i.kind === "file" ? i.file.name : i.folder.name);
const parentOf = (i: Item) => (i.kind === "file" ? i.file.folderId : i.folder.parentId);
const toTarget = (i: Item): TrashTarget => ({ kind: i.kind, id: itemId(i), name: itemName(i) });

/** Starts a download without leaving the page: a temporary anchor click, never fetch. */
export function startDownload(item: Item): void {
  const a = document.createElement("a");
  a.href = item.kind === "file" ? downloadUrl(item.file.id) : zipUrl(item.folder.id);
  a.download = "";
  a.hidden = true;
  document.body.appendChild(a);
  a.click();
  a.remove();
}

/** What the signed-in user may do with these items in this bucket. */
export function useItemPermissions(bucketId: string, items: Item[]) {
  const access = useBucketAccess(bucketId);
  const { data: user } = useQuery({ queryKey: queryKeys.me, queryFn: me, staleTime: Infinity });
  if (!access || items.length === 0) return { write: false, trash: false };
  const meId = user?.id ?? "";
  return {
    write: canWrite(access.permission),
    trash: items.every((i) =>
      i.kind === "file" ? canDeleteFile(access, i.file, meId) : canDeleteFolder(access),
    ),
  };
}

/** Rename, move and trash for one bucket. Each refreshes the affected listings and the storage stats. */
export function useItemActions(bucketId: string) {
  const queryClient = useQueryClient();

  function refresh(folderIds: (string | null)[]) {
    for (const id of new Set(folderIds)) {
      void queryClient.invalidateQueries({ queryKey: queryKeys.items(bucketId, id) });
    }
    void queryClient.invalidateQueries({ queryKey: queryKeys.stats });
    void queryClient.invalidateQueries({ queryKey: ["search", bucketId] });
    void queryClient.invalidateQueries({ queryKey: ["file"] });
  }

  /** Throws the ApiError (a 409 name_taken among them) so the rename dialog can show it inline. */
  async function rename(item: Item, name: string): Promise<void> {
    if (item.kind === "file") await renameFile(item.file.id, name);
    else await renameFolder(item.folder.id, name);
    refresh([parentOf(item)]);
  }

  /** Resolves true when every item moved. Failures are shown as toasts. */
  async function move(items: Item[], target: string | null): Promise<boolean> {
    let ok = true;
    const touched: (string | null)[] = [target];
    for (const item of items) {
      try {
        if (item.kind === "file") await moveFile(item.file.id, target);
        else await moveFolder(item.folder.id, target);
        touched.push(parentOf(item));
      } catch (e) {
        ok = false;
        if (e instanceof ApiError && e.code === "name_taken") toast.error(takenMessage(item.kind, itemName(item)));
        else toast.error(e instanceof ApiError ? e.message : "Can't reach the server. Check your connection.");
      }
    }
    refresh(touched);
    return ok;
  }

  async function trash(items: Item[]): Promise<void> {
    await trashItems(items.map(toTarget), () => refresh(items.map(parentOf)));
  }

  return { rename, move, trash };
}

type BarProps = {
  bucketId: string;
  folderId: string | null;
  files: FileItem[];
  folders: FolderItem[];
  selection: Selection;
};

/** Appears when anything is selected. */
export function SelectionBar({ bucketId, folderId, files, folders, selection }: BarProps) {
  const actions = useItemActions(bucketId);
  const [moving, setMoving] = useState(false);
  const items: Item[] = [
    ...folders.filter((f) => selection.selected.has(folderKey(f.id))).map((folder): Item => ({ kind: "folder", folder })),
    ...files.filter((f) => selection.selected.has(fileKey(f.id))).map((file): Item => ({ kind: "file", file })),
  ];
  const can = useItemPermissions(bucketId, items);
  if (items.length === 0) return null;

  return (
    <div
      role="toolbar"
      aria-label="Selection"
      className="sticky top-2 z-20 flex flex-wrap items-center gap-2 rounded-card border border-line bg-card px-4 py-2.5 shadow-card"
    >
      <span className="mr-auto text-sm font-bold">{items.length} selected</span>
      {can.write ? (
        <Button variant="secondary" size="sm" onClick={() => setMoving(true)}>
          <FolderInput aria-hidden="true" className="h-4 w-4" />
          Move to…
        </Button>
      ) : null}
      {can.trash ? (
        <Button
          variant="secondary"
          size="sm"
          onClick={() => {
            selection.clear();
            void actions.trash(items);
          }}
        >
          <Trash2 aria-hidden="true" className="h-4 w-4" />
          Move to trash
        </Button>
      ) : null}
      {items.length === 1 ? (
        <Button variant="secondary" size="sm" onClick={() => startDownload(items[0])}>
          <Download aria-hidden="true" className="h-4 w-4" />
          {items[0].kind === "folder" ? "Download as zip" : "Download"}
        </Button>
      ) : null}
      <Button variant="ghost" size="sm" onClick={selection.clear}>
        <X aria-hidden="true" className="h-4 w-4" />
        Clear
      </Button>
      <MoveDialog
        bucketId={bucketId}
        sourceFolderId={folderId}
        movingFolderIds={items.flatMap((i) => (i.kind === "folder" ? [i.folder.id] : []))}
        count={items.length}
        open={moving}
        onOpenChange={setMoving}
        onMove={async (target) => {
          const ok = await actions.move(items, target);
          if (ok) selection.clear();
          return ok;
        }}
      />
    </div>
  );
}
