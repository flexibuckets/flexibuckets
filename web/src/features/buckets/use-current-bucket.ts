import { useQuery } from "@tanstack/react-query";
import { useParams } from "@tanstack/react-router";

import { listBuckets, type Access } from "@/api/buckets";
import { queryKeys } from "@/api/client";

/** The bucket id of the matched /b/$bucketId route, or undefined anywhere else. */
export function useCurrentBucketId(): string | undefined {
  return useParams({ strict: false }).bucketId;
}

/** The user's access to a bucket, or undefined while the bucket list loads or for an unknown id. */
export function useBucketAccess(bucketId: string | undefined): Access | undefined {
  const buckets = useQuery({ queryKey: queryKeys.buckets, queryFn: listBuckets });
  return buckets.data?.find((b) => b.id === bucketId)?.access;
}
