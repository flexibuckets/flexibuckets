import { useParams } from "@tanstack/react-router";

/** The bucket id of the matched /b/$bucketId route, or undefined anywhere else. */
export function useCurrentBucketId(): string | undefined {
  return useParams({ strict: false }).bucketId;
}
