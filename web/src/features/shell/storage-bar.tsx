import { useQuery } from "@tanstack/react-query";

import { listBuckets } from "@/api/buckets";
import { getStats } from "@/api/stats";
import { queryKeys } from "@/api/client";
import { useCurrentBucketId } from "@/features/buckets/use-current-bucket";
import { formatBytes } from "@/lib/format";

/** No storage limit is known, so the bar shows how much of the total sits in the current bucket. */
export function StorageBar() {
  const currentId = useCurrentBucketId();
  const { data: stats } = useQuery({ queryKey: queryKeys.stats, queryFn: getStats });
  const { data: buckets } = useQuery({ queryKey: queryKeys.buckets, queryFn: listBuckets });
  // Hidden while loading, on error (a failed stats call is not worth a toast) and with nothing connected.
  if (!stats || !buckets || buckets.length === 0) return null;
  // The bucket in the route, else the first one.
  const current = buckets.find((b) => b.id === currentId) ?? buckets[0];
  const held = stats.perBucket.find((b) => b.id === current.id)?.bytes ?? 0;
  const share = stats.bytes > 0 ? Math.min(1, held / stats.bytes) : 0;
  return (
    <div className="mt-auto shrink-0 border-t border-line px-2.5 pb-1 pt-3.5 font-mono text-[11.5px] text-muted">
      <div>
        {formatBytes(stats.bytes)} · {stats.files.toLocaleString("en-US")} files
      </div>
      <div className="mt-0.5 truncate">in {current.name}</div>
      <div className="mt-2 h-1 overflow-hidden rounded-full bg-track" aria-hidden="true">
        <div data-testid="storage-fill" className="h-full bg-accent" style={{ width: `${Math.round(share * 100)}%` }} />
      </div>
    </div>
  );
}
