import { Archive, File as FileIcon, FileText, Film, Image as ImageIcon, Music, type LucideIcon } from "lucide-react";

import { cn } from "@/lib/utils";

export type FileKind = "image" | "video" | "audio" | "pdf" | "text" | "archive" | "other";

const ARCHIVE_EXT = new Set(["zip", "tar", "gz", "tgz", "bz2", "xz", "7z", "rar"]);
const TEXT_EXT = new Set(["txt", "md", "json", "csv", "xml", "yml", "yaml", "log", "html", "css", "js", "ts"]);
const ARCHIVE_TYPES = new Set([
  "application/zip",
  "application/x-zip-compressed",
  "application/gzip",
  "application/x-gzip",
  "application/x-tar",
  "application/x-7z-compressed",
  "application/vnd.rar",
  "application/x-rar-compressed",
  "application/x-bzip2",
  "application/x-xz",
]);

export function fileKind(type: string, name: string): FileKind {
  const t = type.toLowerCase();
  if (t.startsWith("image/")) return "image";
  if (t.startsWith("video/")) return "video";
  if (t.startsWith("audio/")) return "audio";
  if (t === "application/pdf") return "pdf";
  if (t.startsWith("text/") || t === "application/json" || t === "application/xml") return "text";
  if (ARCHIVE_TYPES.has(t)) return "archive";
  const ext = name.includes(".") ? name.slice(name.lastIndexOf(".") + 1).toLowerCase() : "";
  if (ext === "pdf") return "pdf";
  if (ARCHIVE_EXT.has(ext)) return "archive";
  if (TEXT_EXT.has(ext)) return "text";
  return "other";
}

const KINDS: Record<FileKind, { icon: LucideIcon; tint: string }> = {
  image: { icon: ImageIcon, tint: "bg-t1b text-t1" },
  pdf: { icon: FileText, tint: "bg-t2b text-t2" },
  text: { icon: FileText, tint: "bg-t2b text-t2" },
  video: { icon: Film, tint: "bg-t3b text-t3" },
  audio: { icon: Music, tint: "bg-t3b text-t3" },
  archive: { icon: Archive, tint: "bg-t4b text-t4" },
  other: { icon: FileIcon, tint: "bg-fill-hover text-fg2" },
};

export function FileTypeIcon({ type, name, large }: { type: string; name: string; large?: boolean }) {
  const { icon: Icon, tint } = KINDS[fileKind(type, name)];
  return (
    <span
      aria-hidden="true"
      className={cn("grid shrink-0 place-items-center", tint, large ? "h-14 w-14 rounded-card" : "h-8 w-8 rounded-ctl")}
    >
      <Icon className={large ? "h-7 w-7" : "h-4 w-4"} />
    </span>
  );
}
