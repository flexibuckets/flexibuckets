export type SortKey = "name" | "size" | "modified";
export type SortDir = "asc" | "desc";

type Sortable = { id: string; name: string; size: number; updatedAt: string };

const collator = new Intl.Collator(undefined, { numeric: true, sensitivity: "base" });
const byName = (a: Sortable, b: Sortable) => collator.compare(a.name, b.name);
const byId = (a: Sortable, b: Sortable) => (a.id < b.id ? -1 : a.id > b.id ? 1 : 0);

/**
 * A sorted copy. Ties fall back to name, then id (both ascending) so the order is stable.
 * Callers sort folders and files separately, which keeps folders first.
 */
export function sortItems<T extends Sortable>(items: T[], sort: SortKey, dir: SortDir): T[] {
  const sign = dir === "desc" ? -1 : 1;
  return [...items].sort((a, b) => {
    let primary = 0;
    if (sort === "name") primary = byName(a, b);
    else if (sort === "size") primary = a.size - b.size;
    else primary = Date.parse(a.updatedAt) - Date.parse(b.updatedAt);
    if (primary !== 0) return primary * sign;
    return (sort === "name" ? 0 : byName(a, b)) || byId(a, b);
  });
}
