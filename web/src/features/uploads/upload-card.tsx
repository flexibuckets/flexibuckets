import { ChevronDown, ChevronUp, Pause, Play, RotateCw, X } from "lucide-react";
import { useRef, useState } from "react";
import { toast } from "sonner";

import { ApiError } from "@/api/client";
import { applyCors, NO_CORS_PROVIDERS } from "@/api/buckets";
import { Button } from "@/components/ui/button";
import { CorsHelp } from "@/features/buckets/cors-help";
import { useBucketInfo } from "@/features/buckets/use-current-bucket";
import { formatBytes, formatDuration } from "@/lib/format";
import { CORS_MESSAGE, type UploadJob } from "./engine";
import { uploadEngine, useUploads } from "./store";

const ASK_OWNER = "Ask the bucket owner to allow uploads from this address.";

function progressText(job: UploadJob): string {
  const pct = job.size > 0 ? Math.min(100, Math.floor((job.loaded / job.size) * 100)) : 0;
  switch (job.status) {
    case "queued":
      return "Waiting";
    case "paused":
      return `Paused · ${pct}%`;
    case "done":
      return `Done · ${formatBytes(job.size)}`;
    case "uploading":
      return job.speed > 0 && job.eta !== null
        ? `${pct}% · ${formatBytes(job.speed)}/s · ${formatDuration(job.eta)} left`
        : `${pct}%`;
    default:
      return "";
  }
}

function IconButton({ label, onClick, children }: { label: string; onClick: () => void; children: React.ReactNode }) {
  return (
    <Button variant="ghost" size="icon" aria-label={label} className="h-8 w-8" onClick={onClick}>
      {children}
    </Button>
  );
}

function Row({ job }: { job: UploadJob }) {
  const bucket = useBucketInfo(job.bucketId);
  const access = bucket?.access;
  const noCorsApi = bucket?.provider !== undefined && NO_CORS_PROVIDERS.includes(bucket.provider);
  const [allowing, setAllowing] = useState(false);
  const picker = useRef<HTMLInputElement>(null);
  const pct = job.size > 0 ? Math.min(100, (job.loaded / job.size) * 100) : job.status === "done" ? 100 : 0;
  const cors = job.status === "error" && job.error?.code === "cors";

  async function allow() {
    setAllowing(true);
    try {
      const res = await applyCors(job.bucketId);
      if (res.applied) uploadEngine.retry(job.id);
      else toast.error(res.reason ?? "Couldn't change this bucket's settings.");
    } catch (e) {
      toast.error(e instanceof ApiError ? e.message : "Can't reach the server. Check your connection.");
    } finally {
      setAllowing(false);
    }
  }

  return (
    <li className="grid gap-1.5 px-4 py-2.5">
      <div className="flex items-center gap-1">
        <p className="min-w-0 flex-1 truncate text-sm font-semibold" title={job.name}>
          {job.name}
        </p>
        {job.status === "uploading" || job.status === "queued" ? (
          <IconButton label={`Pause ${job.name}`} onClick={() => uploadEngine.pause(job.id)}>
            <Pause className="h-4 w-4" />
          </IconButton>
        ) : null}
        {job.status === "paused" ? (
          <IconButton label={`Resume ${job.name}`} onClick={() => uploadEngine.resume(job.id)}>
            <Play className="h-4 w-4" />
          </IconButton>
        ) : null}
        {job.status === "error" && !cors ? (
          <IconButton label={`Retry ${job.name}`} onClick={() => uploadEngine.retry(job.id)}>
            <RotateCw className="h-4 w-4" />
          </IconButton>
        ) : null}
        {job.status !== "done" ? (
          <IconButton label={`Cancel ${job.name}`} onClick={() => uploadEngine.cancel(job.id)}>
            <X className="h-4 w-4" />
          </IconButton>
        ) : null}
      </div>
      {job.status === "waiting-file" ? (
        <div className="flex items-center justify-between gap-2">
          <p className="text-[13px] text-fg2">Choose this file again to finish uploading</p>
          <input
            ref={picker}
            type="file"
            hidden
            data-testid="reattach"
            onChange={(e) => {
              const f = e.currentTarget.files?.[0];
              e.currentTarget.value = "";
              if (f && !uploadEngine.reattach(f)) toast.error("That isn't the same file. Choose the original.");
            }}
          />
          <Button variant="secondary" size="sm" onClick={() => picker.current?.click()}>
            Choose file
          </Button>
        </div>
      ) : job.status === "error" ? (
        <div className="grid gap-1.5">
          <p role="alert" className="text-[13px] text-danger">
            {cors ? CORS_MESSAGE : (job.error?.message ?? "Upload failed")}
          </p>
          {cors ? (
            access?.role === "owner" && noCorsApi ? (
              <CorsHelp provider={bucket?.provider} />
            ) : access?.role === "owner" ? (
              <Button size="sm" className="justify-self-start" disabled={allowing} onClick={() => void allow()}>
                Allow uploads
              </Button>
            ) : access ? (
              <p className="text-[13px] text-fg2">{ASK_OWNER}</p>
            ) : null
          ) : null}
        </div>
      ) : (
        <>
          <div
            role="progressbar"
            aria-label={`${job.name} progress`}
            aria-valuenow={Math.round(pct)}
            aria-valuemin={0}
            aria-valuemax={100}
            className="h-1 overflow-hidden rounded-full bg-line"
          >
            <div className="h-full rounded-full bg-accent transition-[width]" style={{ width: `${pct}%` }} />
          </div>
          <p className="font-mono text-xs text-muted">{progressText(job)}</p>
        </>
      )}
    </li>
  );
}

/** Fixed bottom-right queue of uploads; absent when there is nothing to show. */
export function UploadCard() {
  const jobs = useUploads();
  const [open, setOpen] = useState(true);
  if (jobs.length === 0) return null;

  const pending = jobs.filter((j) => j.status !== "done");
  const finished = jobs.filter((j) => j.status === "done");
  const title =
    pending.length === 0 ? "Uploads done" : `Uploading ${pending.length} ${pending.length === 1 ? "file" : "files"}`;

  return (
    <section
      aria-label="Uploads"
      className="fixed inset-x-0 bottom-0 z-30 overflow-hidden rounded-t-card border border-line bg-card shadow-lg min-[640px]:inset-x-auto min-[640px]:bottom-4 min-[640px]:right-4 min-[640px]:w-[380px] min-[640px]:rounded-card"
    >
      <div className="flex items-center gap-1 border-b border-line px-4 py-2">
        <h2 className="flex-1 font-serif text-base font-medium">{title}</h2>
        {finished.length > 0 ? (
          <Button
            variant="ghost"
            size="sm"
            onClick={() => {
              for (const j of finished) uploadEngine.cancel(j.id);
            }}
          >
            Clear finished
          </Button>
        ) : null}
        <IconButton label={open ? "Collapse uploads" : "Expand uploads"} onClick={() => setOpen((o) => !o)}>
          {open ? <ChevronDown className="h-4 w-4" /> : <ChevronUp className="h-4 w-4" />}
        </IconButton>
      </div>
      {open ? (
        <ul className="max-h-[50vh] divide-y divide-line overflow-y-auto">
          {jobs.map((j) => (
            <Row key={j.id} job={j} />
          ))}
        </ul>
      ) : null}
    </section>
  );
}
