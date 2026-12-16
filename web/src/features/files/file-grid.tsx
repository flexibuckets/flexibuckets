import { Link } from "@tanstack/react-router";

import { downloadUrl } from "@/api/files";
import { Checkbox } from "@/components/ui/checkbox";
import { formatBytes } from "@/lib/format";
import { FileTypeIcon, fileKind } from "./file-icon";
import { SharedPill, type FileListProps } from "./file-table";
import { ItemMenu } from "./item-menu";
import { fileKey } from "./selection";

const MAX_THUMB_BYTES = 20 * 1024 * 1024;

export function FileGrid({ bucketId, files, selection }: FileListProps) {
  const ids = files.map((f) => fileKey(f.id));
  return (
    <ul className="grid grid-cols-[repeat(auto-fill,minmax(160px,1fr))] gap-3">
      {files.map((f) => {
        const key = fileKey(f.id);
        const thumb = fileKind(f.type, f.name) === "image" && f.size < MAX_THUMB_BYTES;
        return (
          <li
            key={f.id}
            data-item-row
            data-selected={selection.selected.has(key)}
            className="relative rounded-card border border-line bg-card p-2.5 shadow-card hover:bg-fill-hover data-[selected=true]:bg-hover"
          >
            <Checkbox
              aria-label={`Select ${f.name}`}
              className="absolute left-4 top-4 z-10"
              checked={selection.selected.has(key)}
              onClick={(e) => (e.shiftKey ? selection.range(key, ids) : selection.toggle(key))}
            />
            <ItemMenu bucketId={bucketId} item={{ kind: "file", file: f }} className="absolute right-3.5 top-3.5 z-10 bg-card/90" />
            <Link
              to="/b/$bucketId"
              params={{ bucketId }}
              search={(prev) => ({ ...prev, file: f.id })}
              className="grid gap-2 rounded-ctl focus-visible:outline-2 focus-visible:outline-accent"
            >
              <span className="grid aspect-[4/3] place-items-center overflow-hidden rounded-ctl bg-fill-hover">
                {thumb ? (
                  <img loading="lazy" alt="" src={downloadUrl(f.id, { inline: true })} className="h-full w-full object-cover" />
                ) : (
                  <FileTypeIcon type={f.type} name={f.name} large />
                )}
              </span>
              <span className="min-w-0">
                <span className="block truncate text-[13.5px] font-bold text-fg">{f.name}</span>
                <span className="flex items-center gap-2">
                  <span className="font-mono text-xs text-muted">{formatBytes(f.size)}</span>
                  <SharedPill file={f} />
                </span>
              </span>
            </Link>
          </li>
        );
      })}
    </ul>
  );
}
