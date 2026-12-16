import { Link } from "@tanstack/react-router";

import type { FileItem } from "@/api/files";
import { Checkbox } from "@/components/ui/checkbox";
import { formatBytes, formatRelative } from "@/lib/format";
import { FileTypeIcon } from "./file-icon";
import { ItemMenu } from "./item-menu";
import { fileKey, type Selection } from "./selection";

export type FileListProps = { bucketId: string; files: FileItem[]; selection: Selection };

export function SharedPill({ file }: { file: FileItem }) {
  return file.share ? (
    <span className="rounded-full bg-pillb px-2 py-0.5 text-[11.5px] font-bold text-pill">Shared</span>
  ) : null;
}

export function FileTable({ bucketId, files, selection, searchResults = false }: FileListProps & { searchResults?: boolean }) {
  const ids = files.map((f) => fileKey(f.id));
  const allSelected = files.length > 0 && ids.every((id) => selection.selected.has(id));
  const someSelected = !allSelected && ids.some((id) => selection.selected.has(id));
  return (
    <div className="relative overflow-x-auto rounded-card border border-line bg-card shadow-card">
      <table className="w-full min-w-[480px] border-collapse text-left text-sm">
        <thead>
          <tr className="border-b border-line text-[12.5px] text-muted">
            <th className="w-12 py-2.5 pl-4 pr-2 font-bold">
              <Checkbox
                aria-label="Select all files"
                checked={allSelected ? true : someSelected ? "indeterminate" : false}
                onClick={() => (allSelected ? selection.clear() : selection.all(ids))}
              />
            </th>
            <th className="py-2.5 pr-3 font-bold">Name</th>
            <th className="w-28 py-2.5 pr-3 text-right font-bold">Size</th>
            <th className="w-36 py-2.5 pr-4 font-bold max-[640px]:hidden">Modified</th>
            <th className="w-12 py-2.5 pr-3"><span className="sr-only">Actions</span></th>
          </tr>
        </thead>
        <tbody>
          {files.map((f) => {
            const key = fileKey(f.id);
            return (
              <tr key={f.id} data-item-row className="border-b border-line2 last:border-b-0 hover:bg-fill-hover data-[selected=true]:bg-hover" data-selected={selection.selected.has(key)}>
                <td className="py-2 pl-4 pr-2">
                  <Checkbox
                    aria-label={`Select ${f.name}`}
                    checked={selection.selected.has(key)}
                    onClick={(e) => (e.shiftKey ? selection.range(key, ids) : selection.toggle(key))}
                  />
                </td>
                <td className="max-w-0 py-2 pr-3">
                  <Link
                    to="/b/$bucketId"
                    params={{ bucketId }}
                    search={searchResults ? { folder: f.folderId ?? "", file: f.id } : (prev) => ({ ...prev, file: f.id })}
                    className="flex items-center gap-3 rounded-ctl focus-visible:outline-2 focus-visible:outline-accent"
                  >
                    <FileTypeIcon type={f.type} name={f.name} />
                    <span className="truncate font-bold text-fg">{f.name}</span>
                    <SharedPill file={f} />
                  </Link>
                </td>
                <td className="py-2 pr-3 text-right font-mono text-[13px] text-fg2">{formatBytes(f.size)}</td>
                <td className="py-2 pr-4 text-fg2 max-[640px]:hidden">{formatRelative(f.updatedAt)}</td>
                <td className="py-2 pr-3">
                  <ItemMenu bucketId={bucketId} item={{ kind: "file", file: f }} />
                </td>
              </tr>
            );
          })}
        </tbody>
      </table>
    </div>
  );
}
