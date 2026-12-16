import { useQuery } from "@tanstack/react-query";
import { useParams } from "@tanstack/react-router";

import { listBuckets, type Access, type Bucket } from "@/api/buckets";
import { queryKeys } from "@/api/client";

/** The bucket id of the matched /b/$bucketId route, or undefined anywhere else. */
export function useCurrentBucketId(): string | undefined {
  return useParams({ strict: false }).bucketId;
}

/** The bucket from the cached list, or undefined while it loads or for an unknown id. */
export function useBucketInfo(bucketId: string | undefined): Bucket | undefined {
  const buckets = useQuery({ queryKey: queryKeys.buckets, queryFn: listBuckets });
  return buckets.data?.find((b) => b.id === bucketId);
}

/** The user's access to a bucket, or undefined while the bucket list loads or for an unknown id. */
export function useBucketAccess(bucketId: string | undefined): Access | undefined {
  return useBucketInfo(bucketId)?.access;
}
