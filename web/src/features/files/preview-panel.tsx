import * as Dialog from "@radix-ui/react-dialog";
import { Download, X } from "lucide-react";
import { useState } from "react";
import { useQuery } from "@tanstack/react-query";

import { downloadUrl, getFile } from "@/api/files";
import { Button } from "@/components/ui/button";
import { formatBytes } from "@/lib/format";
import { fileKind, FileTypeIcon } from "./file-icon";
import { TextPreview } from "./text-preview";

const MAX_TEXT_BYTES = 1024 * 1024;

export function PreviewPanel({ bucketId, fileId, onClose, onStep }: {
  bucketId: string;
  fileId: string;
  onClose: () => void;
  onStep: (direction: -1 | 1) => void;
}) {
  const [returnFocus] = useState(() => document.activeElement as HTMLElement | null);
  const file = useQuery({ queryKey: ["file", fileId], queryFn: () => getFile(fileId), retry: false });
  const data = file.data?.bucketId === bucketId ? file.data : undefined;
  const kind = data ? fileKind(data.type, data.name) : "other";
  const src = downloadUrl(fileId, { inline: true });
  return (
    <Dialog.Root open onOpenChange={(open) => !open && onClose()}>
      <Dialog.Portal>
        <Dialog.Overlay className="fixed inset-0 z-40 bg-black/40" />
        <Dialog.Content
          aria-describedby={undefined}
          onCloseAutoFocus={(e) => { e.preventDefault(); if (returnFocus?.isConnected) returnFocus.focus(); }}
          onKeyDown={(e) => {
            if (e.target instanceof HTMLElement && e.target.closest("video,audio,iframe,input,textarea")) return;
            if (e.key === "ArrowLeft" || e.key === "ArrowRight") {
              e.preventDefault();
              onStep(e.key === "ArrowLeft" ? -1 : 1);
            }
          }}
          className="fixed inset-y-0 right-0 z-50 flex w-full flex-col border-l border-line bg-card text-fg shadow-card min-[768px]:w-[420px]"
        >
          <div className="flex items-start gap-3 border-b border-line p-4">
            <div className="min-w-0 flex-1">
              <Dialog.Title className="break-words font-serif text-[21px] font-medium">{data?.name ?? "File preview"}</Dialog.Title>
              {data ? <p className="font-mono text-[13px] text-muted">{formatBytes(data.size)}</p> : null}
            </div>
            {data ? <Button asChild variant="secondary" size="sm"><a href={downloadUrl(fileId)}><Download aria-hidden="true" className="h-4 w-4" /> Download</a></Button> : null}
            <Dialog.Close asChild><Button variant="ghost" size="icon" aria-label="Close preview"><X className="h-5 w-5" /></Button></Dialog.Close>
          </div>
          <div className="flex min-h-0 flex-1 flex-col overflow-auto p-4">
            {file.isPending ? <p aria-busy="true" className="text-sm text-muted">Loading preview…</p> : !data ? (
              <p role="alert" className="text-sm text-muted">Can't show a preview of this file.</p>
            ) : kind === "image" ? (
              <img data-testid="preview-media" src={src} alt={data.name} className="h-full w-full object-contain" />
            ) : kind === "video" ? (
              <video data-testid="preview-media" src={src} controls className="w-full" />
            ) : kind === "audio" ? (
              <audio data-testid="preview-media" src={src} controls className="w-full" />
            ) : kind === "pdf" ? (
              <iframe data-testid="preview-media" src={src} title={`Preview of ${data.name}`} className="min-h-80 w-full flex-1" />
            ) : kind === "text" && data.size <= MAX_TEXT_BYTES ? <TextPreview key={fileId} fileId={fileId} /> : (
              <div className="grid justify-items-center gap-3 py-12 text-center text-sm text-muted">
                <FileTypeIcon type={data.type} name={data.name} large />
                <p>No preview for this file type</p>
              </div>
            )}
          </div>
        </Dialog.Content>
      </Dialog.Portal>
    </Dialog.Root>
  );
}
