import { toast } from "sonner";

import { ApiError } from "@/api/client";
import { deleteFile, deleteFolder, type DeleteResult, type FailedFile } from "@/api/files";
import { restoreItem } from "@/api/trash";

export type { DeleteResult };

export type TrashTarget = { kind: "file" | "folder"; id: string; name: string };

const plural = (n: number, one: string, many: string) => `${n} ${n === 1 ? one : many}`;

/**
 * Warns about objects that couldn't be deleted: a 207 body from a folder delete, or a 502 for
 * a single file. Shows the first path, then "and <k> more". Shows nothing when `failed` is empty.
 */
export function reportDeleteFailures(status: number, result: DeleteResult): void {
  const { failed } = result;
  if (status >= 500 && failed.length === 0) {
    toast.warning("Storage couldn't delete all items. Try again.");
    return;
  }
  if (failed.length === 0) return;
  const rest = failed.length - 1;
  const where = rest > 0 ? `${failed[0].path} and ${rest} more` : failed[0].path;
  toast.warning(`${plural(failed.length, "item", "items")} couldn't be deleted: ${where}`);
}

/**
 * Moves each item to the trash, one request at a time, then shows one toast with Undo.
 * `onChange` runs after the deletes and again after an undo, so listings can refresh.
 */
export async function trashItems(items: TrashTarget[], onChange: () => void = () => {}): Promise<void> {
  const done: TrashTarget[] = [];
  const failed: FailedFile[] = [];
  let status = 200;
  for (const item of items) {
    try {
      const res = item.kind === "file" ? await deleteFile(item.id) : await deleteFolder(item.id);
      done.push(item);
      if (res.status === 207) status = 207;
      failed.push(...res.result.failed);
    } catch (e) {
      if (status !== 207) status = e instanceof ApiError ? e.status : 502;
      failed.push({ id: item.id, path: item.name, error: e instanceof Error ? e.message : "" });
    }
  }
  onChange();
  if (done.length > 0) {
    toast.success(`Moved ${plural(done.length, "item", "items")} to trash`, {
      action: {
        label: "Undo",
        onClick: () => void undo(done, onChange),
      },
    });
  }
  reportDeleteFailures(status, { trashed: true, deletedFiles: 0, deletedFolders: 0, failed });
}

async function undo(items: TrashTarget[], onChange: () => void): Promise<void> {
  let problems = 0;
  for (const item of items) {
    try {
      await restoreItem(item.kind, item.id);
    } catch {
      problems++;
    }
  }
  onChange();
  if (problems > 0) toast.error(`${plural(problems, "item", "items")} couldn't be restored. Try the trash page.`);
}
