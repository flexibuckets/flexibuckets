import { useCallback, useRef, useState } from "react";

export const fileKey = (id: string) => `f:${id}`;
export const folderKey = (id: string) => `d:${id}`;

/** Selected ids are prefixed `f:` (file) or `d:` (folder). */
export function useSelection() {
  const [selected, setSelected] = useState<Set<string>>(new Set());
  const anchor = useRef<string | null>(null);

  const toggle = useCallback((id: string) => {
    anchor.current = id;
    setSelected((prev) => {
      const next = new Set(prev);
      if (!next.delete(id)) next.add(id);
      return next;
    });
  }, []);

  /** Adds everything between the last toggled id and `id` (inclusive) in `orderedIds`. */
  const range = useCallback((id: string, orderedIds: string[]) => {
    const from = anchor.current === null ? -1 : orderedIds.indexOf(anchor.current);
    const to = orderedIds.indexOf(id);
    if (from === -1 || to === -1) {
      anchor.current = id;
      setSelected((prev) => new Set(prev).add(id));
      return;
    }
    const [lo, hi] = from < to ? [from, to] : [to, from];
    setSelected((prev) => {
      const next = new Set(prev);
      for (const x of orderedIds.slice(lo, hi + 1)) next.add(x);
      return next;
    });
  }, []);

  const clear = useCallback(() => {
    anchor.current = null;
    setSelected(new Set());
  }, []);

  const all = useCallback((ids: string[]) => {
    anchor.current = null;
    setSelected(new Set(ids));
  }, []);

  return { selected, toggle, range, clear, all };
}

export type Selection = ReturnType<typeof useSelection>;
