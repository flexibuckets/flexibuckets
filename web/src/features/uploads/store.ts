import { useEffect, useSyncExternalStore } from "react";
import { useQueryClient } from "@tanstack/react-query";
import { queryKeys } from "@/api/client";
import { abortUpload, completeUpload, getUpload, signParts, startUpload } from "@/api/uploads";
import { UploadEngine, type UploadJob } from "./engine";
import { putWithProgress } from "./xhr";

export const uploadEngine = new UploadEngine({
  api: { startUpload, signParts, getUpload, completeUpload, abortUpload },
  put: putWithProgress,
});

/** Jobs whose finished upload has already refreshed the listing and stats. */
const refreshed = new Set<string>();

/** The upload queue; refreshes the target folder and stats when a job finishes. */
export function useUploads(): UploadJob[] {
  const jobs = useSyncExternalStore(uploadEngine.subscribe, uploadEngine.getSnapshot);
  const queryClient = useQueryClient();
  useEffect(() => {
    let stats = false;
    for (const job of jobs) {
      if (job.status !== "done" || refreshed.has(job.id)) continue;
      refreshed.add(job.id);
      stats = true;
      void queryClient.invalidateQueries({ queryKey: queryKeys.items(job.bucketId, job.folderId) });
    }
    if (stats) void queryClient.invalidateQueries({ queryKey: queryKeys.stats });
  }, [jobs, queryClient]);
  return jobs;
}
