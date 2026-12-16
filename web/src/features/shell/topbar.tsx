import { useQuery } from "@tanstack/react-query";
import { useNavigate, useSearch } from "@tanstack/react-router";
import { useEffect, useState, type Ref } from "react";
import { FolderPlus, Menu, Search, Upload } from "lucide-react";

import { canWrite, listBuckets } from "@/api/buckets";
import { queryKeys } from "@/api/client";
import { Button } from "@/components/ui/button";
import { Input } from "@/components/ui/input";
import { useCurrentBucketId } from "@/features/buckets/use-current-bucket";
import { NewFolderDialog } from "@/features/files/new-folder-dialog";
import { UploadMenu } from "@/features/uploads/pickers";
import { ThemeToggle } from "./theme-toggle";
import { UserMenu } from "./user-menu";

export function Topbar({ onOpenMenu, menuRef }: { onOpenMenu: () => void; menuRef?: Ref<HTMLButtonElement> }) {
  const buckets = useQuery({ queryKey: queryKeys.buckets, queryFn: listBuckets });
  const noBuckets = buckets.isSuccess && buckets.data.length === 0;
  const bucketId = useCurrentBucketId();
  const search = useSearch({ strict: false });
  const folderId = search.folder || null;
  const navigate = useNavigate();
  const [query, setQuery] = useState(search.q ?? "");
  useEffect(() => setQuery(search.q ?? ""), [search.q, bucketId]);
  const [newFolderOpen, setNewFolderOpen] = useState(false);
  const current = buckets.data?.find((b) => b.id === bucketId);
  // Read-only buckets get no New folder button at all. Outside a bucket it stays inert.
  const showNewFolder = !bucketId || (!!current && canWrite(current.access.permission));
  // Outside a bucket both buttons stay, inert, so the layout doesn't jump.
  const inert = {
    "aria-disabled": true,
    title: noBuckets ? "Connect a bucket first" : undefined,
    className: "aria-disabled:cursor-not-allowed aria-disabled:opacity-50",
  } as const;
  return (
    <header className="flex items-center gap-3 px-4 pb-1.5 pt-[18px] min-[860px]:px-7">
      <Button
        variant="secondary"
        size="icon"
        ref={menuRef}
        aria-label="Open menu"
        className="min-[860px]:hidden"
        onClick={onOpenMenu}
      >
        <Menu className="h-[18px] w-[18px]" />
      </Button>
      <form className="relative min-w-0 flex-1" onSubmit={(e) => {
        e.preventDefault();
        const q = query.trim();
        if (current && q) void navigate({ to: "/b/$bucketId/search", params: { bucketId: current.id }, search: { q } });
      }}>
        <Search aria-hidden="true" className="pointer-events-none absolute left-3.5 top-1/2 h-[18px] w-[18px] -translate-y-1/2 text-muted" />
        <Input
          type="search"
          aria-label="Search"
          placeholder={current ? `Search ${current.name}` : "Open a bucket to search"}
          className="pl-10"
          disabled={!current}
          maxLength={255}
          value={query}
          onChange={(e) => setQuery(e.target.value)}
        />
      </form>
      {showNewFolder ? (
        current ? (
          <Button variant="secondary" aria-label="New folder" onClick={() => setNewFolderOpen(true)}>
            <FolderPlus className="h-[18px] w-[18px]" />
            <span className="max-[640px]:hidden">New folder</span>
          </Button>
        ) : (
          <Button variant="secondary" aria-label="New folder" onClick={(e) => e.preventDefault()} {...inert}>
            <FolderPlus className="h-[18px] w-[18px]" />
            <span className="max-[640px]:hidden">New folder</span>
          </Button>
        )
      ) : null}
      {current ? (
        <NewFolderDialog bucketId={current.id} parentId={folderId} open={newFolderOpen} onOpenChange={setNewFolderOpen} />
      ) : null}
      {!current ? (
        <Button aria-label="Upload" onClick={(e) => e.preventDefault()} {...inert}>
          <Upload className="h-[18px] w-[18px]" />
          <span className="max-[640px]:hidden">Upload</span>
        </Button>
      ) : showNewFolder ? (
        <UploadMenu bucketId={current.id} folderId={folderId} />
      ) : null}
      <ThemeToggle />
      <UserMenu />
    </header>
  );
}
