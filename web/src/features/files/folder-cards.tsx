import { Link } from "@tanstack/react-router";
import { Folder } from "lucide-react";

import type { FolderItem } from "@/api/files";
import { ItemMenu } from "./item-menu";

const TINTS = ["bg-t1b text-t1", "bg-t2b text-t2", "bg-t3b text-t3", "bg-t4b text-t4"] as const;

export const itemCount = (n: number) => `${n} ${n === 1 ? "item" : "items"}`;

export function FolderCards({ bucketId, folders }: { bucketId: string; folders: FolderItem[] }) {
  if (folders.length === 0) return null;
  return (
    <ul className="grid grid-cols-[repeat(auto-fill,minmax(200px,1fr))] gap-3">
      {folders.map((f, i) => (
        <li key={f.id} data-item-row className="relative">
          <Link
            to="/b/$bucketId"
            params={{ bucketId }}
            search={(prev) => ({ ...prev, folder: f.id, file: undefined })}
            className="flex items-center gap-3 rounded-card border border-line bg-card p-3.5 pr-12 text-fg shadow-card hover:bg-fill-hover focus-visible:outline-2 focus-visible:outline-accent"
          >
            <span aria-hidden="true" className={`grid h-11 w-11 shrink-0 place-items-center rounded-ctl ${TINTS[i % TINTS.length]}`}>
              <Folder className="h-5 w-5" />
            </span>
            <span className="min-w-0">
              <span className="block truncate text-[14.5px] font-bold">{f.name}</span>
              <span className="block text-[13px] text-muted">{itemCount(f.items)}</span>
            </span>
          </Link>
          <ItemMenu bucketId={bucketId} item={{ kind: "folder", folder: f }} className="absolute right-3 top-1/2 -translate-y-1/2" />
        </li>
      ))}
    </ul>
  );
}
