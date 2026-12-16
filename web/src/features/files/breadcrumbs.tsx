import { Link } from "@tanstack/react-router";
import { ChevronRight } from "lucide-react";

import type { Crumb } from "@/api/files";

const link = "rounded-ctl text-fg2 hover:text-fg hover:underline focus-visible:outline-2 focus-visible:outline-accent";

/** `bucket › a › b`; every crumb is a link, the last one included. */
export function Breadcrumbs({ bucketId, bucketName, path }: { bucketId: string; bucketName: string; path: Crumb[] }) {
  return (
    <nav aria-label="Breadcrumb" className="flex flex-wrap items-center gap-1 text-sm">
      <Link to="/b/$bucketId" params={{ bucketId }} search={(prev) => ({ ...prev, folder: undefined, file: undefined })} className={link}>
        {bucketName}
      </Link>
      {path.map((c) => (
        <span key={c.id} className="flex items-center gap-1">
          <ChevronRight aria-hidden="true" className="h-3.5 w-3.5 text-muted" />
          <Link to="/b/$bucketId" params={{ bucketId }} search={(prev) => ({ ...prev, folder: c.id, file: undefined })} className={link}>
            {c.name}
          </Link>
        </span>
      ))}
    </nav>
  );
}
