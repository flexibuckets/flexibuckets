import { useSyncExternalStore } from "react";
import { queryKeys } from "@/api/client";
import { abortUpload, completeUpload, getUpload, signParts, startUpload } from "@/api/uploads";
import { queryClient } from "@/lib/query-client";
import { UploadEngine, type UploadJob } from "./engine";
import { putWithProgress } from "./xhr";

export const uploadEngine = new UploadEngine({
  api: { startUpload, signParts, getUpload, completeUpload, abortUpload },
  put: putWithProgress,
});

// Refresh the target folder and stats when a job finishes, whether or not any component is mounted.
let seenDone = new Set<string>();
uploadEngine.subscribe(() => {
  const done = new Set<string>();
  let stats = false;
  for (const job of uploadEngine.getSnapshot()) {
    if (job.status !== "done") continue;
    done.add(job.id);
    if (seenDone.has(job.id)) continue;
    stats = true;
    void queryClient.invalidateQueries({ queryKey: queryKeys.items(job.bucketId, job.folderId) });
  }
  if (stats) void queryClient.invalidateQueries({ queryKey: queryKeys.stats });
  // Only jobs still listed are kept, so dismissed jobs don't accumulate.
  seenDone = done;
});

/** The upload queue, for rendering. */
export function useUploads(): UploadJob[] {
  return useSyncExternalStore(uploadEngine.subscribe, uploadEngine.getSnapshot);
}
