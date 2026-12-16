import { Link, getRouteApi } from "@tanstack/react-router";
import { ArrowDownUp, LayoutGrid, List } from "lucide-react";
import { useMemo, useState } from "react";

import { ApiError } from "@/api/client";
import { Button } from "@/components/ui/button";
import {
  DropdownMenu,
  DropdownMenuContent,
  DropdownMenuLabel,
  DropdownMenuRadioGroup,
  DropdownMenuRadioItem,
  DropdownMenuSeparator,
  DropdownMenuTrigger,
} from "@/components/ui/dropdown-menu";
import { useBucketAccess } from "@/features/buckets/use-current-bucket";
import { DropZone } from "@/features/uploads/drop-zone";
import { canWrite } from "@/api/buckets";
import { cn } from "@/lib/utils";
import { Breadcrumbs } from "./breadcrumbs";
import { FileGrid } from "./file-grid";
import { FileTable } from "./file-table";
import { SelectionBar } from "./actions";
import { FolderCards } from "./folder-cards";
import { useSelection } from "./selection";
import { sortItems, type SortDir, type SortKey } from "./sort";
import { useListing } from "./use-listing";
import { PreviewPanel } from "./preview-panel";

export type BrowserSearch = { folder?: string; sort?: SortKey; dir?: SortDir; file?: string };

/** Anything unrecognised is dropped, so a hand-edited URL falls back to name / asc. */
export function validateBrowserSearch(s: Record<string, unknown>): BrowserSearch {
  const str = (v: unknown) => (typeof v === "string" && v ? v : undefined);
  return {
    folder: typeof s.folder === "string" ? s.folder : undefined,
    sort: s.sort === "name" || s.sort === "size" || s.sort === "modified" ? s.sort : undefined,
    dir: s.dir === "asc" || s.dir === "desc" ? s.dir : undefined,
    file: str(s.file),
  };
}

const route = getRouteApi("/app/b/$bucketId");

const VIEW_KEY = "fb-view";
type View = "list" | "grid";

function readView(): View {
  return localStorage.getItem(VIEW_KEY) === "grid" ? "grid" : "list";
}

const SORT_LABELS: Record<SortKey, string> = { name: "Name", size: "Size", modified: "Modified" };

export function FileBrowser() {
  const { bucketId } = route.useParams();
  const { folder } = route.useSearch();
  // A new folder is a new listing: selection and error state start over.
  return <BrowserBody key={`${bucketId}/${folder ?? ""}`} bucketId={bucketId} folderId={folder || null} />;
}

function BrowserBody({ bucketId, folderId }: { bucketId: string; folderId: string | null }) {
  const search = route.useSearch();
  const navigate = route.useNavigate();
  const sort = search.sort ?? "name";
  const dir = search.dir ?? "asc";
  const listing = useListing(bucketId, folderId);
  const access = useBucketAccess(bucketId);
  const selection = useSelection();
  const [view, setView] = useState<View>(readView);

  const folders = useMemo(() => sortItems(listing.data?.folders ?? [], sort, dir), [listing.data, sort, dir]);
  const files = useMemo(() => sortItems(listing.data?.files ?? [], sort, dir), [listing.data, sort, dir]);
  const currentIndex = files.findIndex((file) => file.id === search.file);

  if (listing.isError) {
    const gone = listing.error instanceof ApiError && listing.error.status === 404;
    return (
      <div className="grid justify-items-start gap-3 py-6">
        <p role="alert" className="text-sm text-fg2">
          {gone
            ? "This folder doesn't exist anymore"
            : listing.error instanceof ApiError
              ? listing.error.message
              : "Can't reach the server. Check your connection."}
        </p>
        {gone ? (
          <Link
            to="/b/$bucketId"
            params={{ bucketId }}
            search={{}}
            className="text-sm font-bold text-accent hover:underline"
          >
            Go to the bucket root
          </Link>
        ) : (
          <Button variant="secondary" onClick={() => void listing.refetch()}>
            Try again
          </Button>
        )}
      </div>
    );
  }

  if (!listing.data) return <div aria-busy="true" className="h-40" />;

  const { bucket, folder, path } = listing.data;
  const empty = folders.length === 0 && files.length === 0;

  function setViewMode(v: View) {
    localStorage.setItem(VIEW_KEY, v);
    setView(v);
  }

  return (
    <DropZone
      bucketId={bucketId}
      folderId={folderId}
      folderName={folder?.name ?? bucket.name}
      enabled={canWrite((access ?? bucket.access).permission)}
    >
    <div className="grid gap-5">
      <div className="grid gap-1.5">
        <h1 className="mt-2.5 font-serif text-[30px] font-medium">{folder?.name ?? bucket.name}</h1>
        <Breadcrumbs bucketId={bucketId} bucketName={bucket.name} path={path} />
      </div>

      <SelectionBar bucketId={bucketId} folderId={folderId} files={files} folders={folders} selection={selection} />

      <FolderCards bucketId={bucketId} folders={folders} />

      {empty ? (
        <div className="grid justify-items-center gap-1 rounded-card border border-dashed border-line px-6 py-14 text-center">
          <p className="font-serif text-[21px] font-medium">This folder is empty</p>
          <p className="text-sm text-muted">Drop files here or use Upload.</p>
        </div>
      ) : files.length > 0 ? (
        <section className="grid gap-3">
          <div className="flex items-center justify-between gap-3">
            <h2 className="font-serif text-xl font-medium">Files</h2>
            <div className="flex items-center gap-2">
              <DropdownMenu>
                <DropdownMenuTrigger asChild>
                  <Button variant="secondary" size="sm">
                    <ArrowDownUp className="h-4 w-4" />
                    {SORT_LABELS[sort]}
                  </Button>
                </DropdownMenuTrigger>
                <DropdownMenuContent align="end">
                  <DropdownMenuLabel>Sort by</DropdownMenuLabel>
                  <DropdownMenuRadioGroup
                    value={sort}
                    onValueChange={(v) => void navigate({ search: (prev) => ({ ...prev, sort: v as SortKey }) })}
                  >
                    {(Object.keys(SORT_LABELS) as SortKey[]).map((k) => (
                      <DropdownMenuRadioItem key={k} value={k}>
                        {SORT_LABELS[k]}
                      </DropdownMenuRadioItem>
                    ))}
                  </DropdownMenuRadioGroup>
                  <DropdownMenuSeparator />
                  <DropdownMenuRadioGroup
                    value={dir}
                    onValueChange={(v) => void navigate({ search: (prev) => ({ ...prev, dir: v as SortDir }) })}
                  >
                    <DropdownMenuRadioItem value="asc">Ascending</DropdownMenuRadioItem>
                    <DropdownMenuRadioItem value="desc">Descending</DropdownMenuRadioItem>
                  </DropdownMenuRadioGroup>
                </DropdownMenuContent>
              </DropdownMenu>
              <div className="flex rounded-ctl border border-line bg-card p-0.5">
                {(["list", "grid"] as const).map((v) => (
                  <button
                    key={v}
                    type="button"
                    aria-label={v === "list" ? "List view" : "Grid view"}
                    aria-pressed={view === v}
                    onClick={() => setViewMode(v)}
                    className={cn(
                      "grid h-8 w-8 place-items-center rounded-[8px] text-fg2 focus-visible:outline-2 focus-visible:outline-accent",
                      view === v ? "bg-hover text-fg" : "hover:bg-fill-hover",
                    )}
                  >
                    {v === "list" ? <List className="h-4 w-4" /> : <LayoutGrid className="h-4 w-4" />}
                  </button>
                ))}
              </div>
            </div>
          </div>
          {view === "list" ? (
            <FileTable bucketId={bucketId} files={files} selection={selection} />
          ) : (
            <FileGrid bucketId={bucketId} files={files} selection={selection} />
          )}
        </section>
      ) : null}
    </div>
    {search.file ? (
      <PreviewPanel
        bucketId={bucketId}
        fileId={search.file}
        onClose={() => void navigate({ search: (prev) => ({ ...prev, file: undefined }), replace: true })}
        onStep={(direction) => {
          const next = currentIndex < 0 ? undefined : files[currentIndex + direction];
          if (next) void navigate({ search: (prev) => ({ ...prev, file: next.id }), replace: true });
        }}
      />
    ) : null}
    </DropZone>
  );
}
