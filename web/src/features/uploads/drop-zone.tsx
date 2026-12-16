import { useRef, useState, type DragEvent, type ReactNode } from "react";

import { startUploads } from "./pickers";

function hasFiles(e: DragEvent): boolean {
  return Array.from(e.dataTransfer.types).includes("Files");
}

/** Wraps the browser: dragging files over it shows an outline, dropping queues them into the folder. */
export function DropZone({
  bucketId,
  folderId,
  folderName,
  enabled,
  children,
}: {
  bucketId: string;
  folderId: string | null;
  folderName: string;
  enabled: boolean;
  children: ReactNode;
}) {
  const [over, setOver] = useState(false);
  // dragenter/dragleave also fire for children, so count them.
  const depth = useRef(0);

  if (!enabled) return <>{children}</>;

  return (
    <div
      className="relative"
      onDragEnter={(e) => {
        if (!hasFiles(e)) return;
        e.preventDefault();
        depth.current++;
        setOver(true);
      }}
      onDragOver={(e) => {
        if (hasFiles(e)) e.preventDefault();
      }}
      onDragLeave={(e) => {
        if (!hasFiles(e)) return;
        depth.current = Math.max(0, depth.current - 1);
        if (depth.current === 0) setOver(false);
      }}
      onDrop={(e) => {
        if (!hasFiles(e)) return;
        e.preventDefault();
        depth.current = 0;
        setOver(false);
        void startUploads(bucketId, folderId, e.dataTransfer.items);
      }}
    >
      {children}
      {over ? (
        <div
          aria-hidden="true"
          className="pointer-events-none absolute -inset-2 z-10 grid place-items-center rounded-card border-2 border-dashed border-accent bg-bg/80"
        >
          <p className="font-serif text-[21px] font-medium text-accent">Drop to upload to {folderName}</p>
        </div>
      ) : null}
    </div>
  );
}
