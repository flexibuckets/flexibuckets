import { Download, FolderInput, MoreHorizontal, Pencil, Share2, Trash2 } from "lucide-react";
import { useEffect, useRef, useState } from "react";

import {
  DropdownMenu,
  DropdownMenuContent,
  DropdownMenuItem,
  DropdownMenuSeparator,
  DropdownMenuTrigger,
} from "@/components/ui/dropdown-menu";
import { cn } from "@/lib/utils";
import { itemId, itemName, startDownload, useItemActions, useItemPermissions, type Item } from "./actions";
import { MoveDialog } from "./move-dialog";
import { RenameDialog } from "./rename-dialog";
import { ShareDialog } from "@/features/shares/share";

type Props = { bucketId: string; item: Item; className?: string };

/**
 * The "⋯" button for one row or card. Right-clicking the nearest ancestor marked
 * `data-item-row` opens the same menu.
 */
export function ItemMenu({ bucketId, item, className }: Props) {
  const trigger = useRef<HTMLButtonElement>(null);
  const [open, setOpen] = useState(false);
  const [point, setPoint] = useState<{ x: number; y: number }>();
  const [dialog, setDialog] = useState<"rename" | "move" | "share" | null>(null);
  const can = useItemPermissions(bucketId, [item]);
  const actions = useItemActions(bucketId);

  useEffect(() => {
    const row = trigger.current?.closest("[data-item-row]");
    if (!row) return;
    const onContext = (e: MouseEvent) => {
      // Keep the browser menu on links and controls.
      if (e.target instanceof Element && e.target.closest("a,button,input,select,textarea,[contenteditable]")) return;
      e.preventDefault();
      setPoint({ x: e.clientX, y: e.clientY });
      setOpen(true);
    };
    row.addEventListener("contextmenu", onContext as EventListener);
    return () => row.removeEventListener("contextmenu", onContext as EventListener);
  }, []);

  const name = itemName(item);
  const folderId = item.kind === "file" ? item.file.folderId : item.folder.parentId;

  return (
    <>
      <DropdownMenu open={open} onOpenChange={(next) => { setOpen(next); if (!next) setPoint(undefined); }}>
        <DropdownMenuTrigger asChild>
          <button
            ref={trigger}
            type="button"
            style={point ? { position: "fixed", left: point.x, top: point.y, width: 1, height: 1, opacity: 0, pointerEvents: "none", translate: "none" } : undefined}
            aria-label={`Actions for ${name}`}
            className={cn(
              "grid h-8 w-8 place-items-center rounded-ctl text-fg2 hover:bg-fill-hover hover:text-fg focus-visible:outline-2 focus-visible:outline-accent",
              className,
            )}
          >
            <MoreHorizontal aria-hidden="true" className="h-[18px] w-[18px]" />
          </button>
        </DropdownMenuTrigger>
        <DropdownMenuContent
          align="end"
          // A dialog is taking focus; returning it to the trigger would steal it back.
          onCloseAutoFocus={(e) => dialog && e.preventDefault()}
        >
          <DropdownMenuItem onSelect={() => startDownload(item)}>
            <Download aria-hidden="true" className="h-4 w-4" />
            {item.kind === "folder" ? "Download as zip" : "Download"}
          </DropdownMenuItem>
          {can.write ? (
            <>
              <DropdownMenuItem onSelect={() => setDialog("share")}><Share2 className="h-4 w-4" />Share</DropdownMenuItem>
              <DropdownMenuItem onSelect={() => setDialog("rename")}>
                <Pencil aria-hidden="true" className="h-4 w-4" />
                Rename
              </DropdownMenuItem>
              <DropdownMenuItem onSelect={() => setDialog("move")}>
                <FolderInput aria-hidden="true" className="h-4 w-4" />
                Move to…
              </DropdownMenuItem>
            </>
          ) : null}
          {can.trash ? (
            <>
              <DropdownMenuSeparator />
              <DropdownMenuItem danger onSelect={() => void actions.trash([item])}>
                <Trash2 aria-hidden="true" className="h-4 w-4" />
                Move to trash
              </DropdownMenuItem>
            </>
          ) : null}
        </DropdownMenuContent>
      </DropdownMenu>
      {dialog === "rename" ? (
        <RenameDialog
          target={{ kind: item.kind, name }}
          open
          onOpenChange={(o) => !o && setDialog(null)}
          onRename={(n) => actions.rename(item, n)}
        />
      ) : null}
      {dialog === "share" && <ShareDialog kind={item.kind} id={itemId(item)} name={name}
        hasShare={!!(item.kind === "file" ? item.file.share : item.folder.share)} close={() => setDialog(null)} />}
      {dialog === "move" ? (
        <MoveDialog
          bucketId={bucketId}
          sourceFolderId={folderId}
          movingFolderIds={item.kind === "folder" ? [itemId(item)] : []}
          count={1}
          open
          onOpenChange={(o) => !o && setDialog(null)}
          onMove={(target) => actions.move([item], target)}
        />
      ) : null}
    </>
  );
}
