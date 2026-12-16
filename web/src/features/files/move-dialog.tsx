import { useState } from "react";

import { Dialog, DialogContent, DialogTitle } from "@/components/ui/dialog";
import { FolderPicker } from "./folder-picker";

type Props = {
  bucketId: string;
  /** Folder the items are in now; where the picker opens. */
  sourceFolderId: string | null;
  /** Ids of the folders being moved. */
  movingFolderIds: string[];
  count: number;
  open: boolean;
  onOpenChange: (open: boolean) => void;
  /** Resolves true when everything moved; the dialog stays open on false. */
  onMove: (folderId: string | null) => Promise<boolean>;
};

export function MoveDialog({ bucketId, sourceFolderId, movingFolderIds, count, open, onOpenChange, onMove }: Props) {
  const [pending, setPending] = useState(false);
  return (
    <Dialog open={open} onOpenChange={(o) => !pending && onOpenChange(o)}>
      <DialogContent aria-describedby={undefined}>
        <DialogTitle>{count === 1 ? "Move to…" : `Move ${count} items to…`}</DialogTitle>
        <FolderPicker
          bucketId={bucketId}
          initialFolderId={sourceFolderId}
          sourceFolderId={sourceFolderId}
          excludeIds={movingFolderIds}
          pending={pending}
          onPick={(id) => {
            setPending(true);
            void onMove(id)
              .then((ok) => ok && onOpenChange(false))
              .finally(() => setPending(false));
          }}
        />
      </DialogContent>
    </Dialog>
  );
}
