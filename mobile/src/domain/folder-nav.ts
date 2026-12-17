import type { Crumb } from "../api/types";

export type FolderNav = { kind: "stay" } | { kind: "push" } | { kind: "back"; levels: number };

/**
 * How to reach `target` from the folder on screen. A subfolder is pushed, so the Android
 * Back button goes up one level. A parent from the breadcrumb (or the bucket root, when
 * `target` is undefined) is already in the history: each folder was pushed from its parent,
 * so go back the number of levels between them instead of stacking another copy.
 */
export function folderNav(current: string | undefined, target: string | undefined, path: Crumb[]): FolderNav {
  if ((target ?? "") === (current ?? "")) return { kind: "stay" };
  const depth = path.length;
  if (!target) return { kind: "back", levels: depth };
  const at = path.findIndex((c) => c.id === target);
  return at >= 0 ? { kind: "back", levels: depth - (at + 1) } : { kind: "push" };
}
