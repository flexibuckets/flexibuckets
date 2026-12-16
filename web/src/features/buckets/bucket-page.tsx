import { useQuery } from "@tanstack/react-query";

import { listBuckets } from "@/api/buckets";
import { queryKeys } from "@/api/client";
import { useCurrentBucketId } from "./use-current-bucket";

/** Placeholder until the file browser arrives; the title is the bucket's name. */
export function BucketPage() {
  const id = useCurrentBucketId();
  const buckets = useQuery({ queryKey: queryKeys.buckets, queryFn: listBuckets });
  const bucket = buckets.data?.find((b) => b.id === id);
  return <h1 className="my-2.5 font-serif text-[30px] font-medium">{bucket?.name ?? ""}</h1>;
}
