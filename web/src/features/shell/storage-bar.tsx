import { useQuery } from "@tanstack/react-query";

import { getStats } from "@/api/stats";
import { queryKeys } from "@/api/client";
import { formatBytes } from "@/lib/format";

/** No storage limit is known, so the bar shows the share held by the largest bucket. */
export function StorageBar() {
  const { data: stats } = useQuery({ queryKey: queryKeys.stats, queryFn: getStats });
  // Hidden while loading and on error: a failed stats call is not worth a toast.
  if (!stats) return null;
  const largest = Math.max(0, ...stats.perBucket.map((b) => b.bytes));
  const share = stats.bytes > 0 ? Math.min(1, largest / stats.bytes) : 0;
  return (
    <div className="mt-auto shrink-0 border-t border-line px-2.5 pb-1 pt-3.5 font-mono text-[11.5px] text-muted">
      <div>
        {formatBytes(stats.bytes)} · {stats.files.toLocaleString("en-US")} files
      </div>
      <div className="mt-2 h-1 overflow-hidden rounded-full bg-track" aria-hidden="true">
        <div className="h-full bg-accent" style={{ width: `${Math.round(share * 100)}%` }} />
      </div>
    </div>
  );
}
