import { useQuery } from "@tanstack/react-query";

import { queryKeys } from "@/api/client";
import { listAllItems } from "@/api/files";

/** Every folder and file directly inside `folderId` (null is the bucket root). */
export function useListing(bucketId: string, folderId: string | null) {
  return useQuery({
    queryKey: queryKeys.items(bucketId, folderId),
    queryFn: ({ signal }) => listAllItems(bucketId, folderId, signal),
  });
}
