import { useQuery } from "@tanstack/react-query";

import { searchBucket } from "@/api/files";
import { queryKeys } from "@/api/client";
import { Button } from "@/components/ui/button";
import { SelectionBar } from "./actions";
import { FileTable } from "./file-table";
import { FolderCards } from "./folder-cards";
import { useSelection } from "./selection";

export function validateSearch(search: Record<string, unknown>): { q: string } {
  return { q: typeof search.q === "string" ? search.q.trim().slice(0, 255) : "" };
}

export function SearchPage({ bucketId, q }: { bucketId: string; q: string }) {
  const selection = useSelection();
  const results = useQuery({
    queryKey: queryKeys.search(bucketId, q),
    queryFn: () => searchBucket(bucketId, q),
    enabled: q.length > 0,
  });
  if (!q) return <p className="py-6 text-sm text-muted">Enter a search term.</p>;
  if (results.isPending) return <div aria-busy="true" className="h-40" />;
  if (results.isError) return (
    <div className="grid justify-items-start gap-3 py-6">
      <p role="alert" className="text-sm text-fg2">Can't load search results.</p>
      <Button variant="secondary" onClick={() => void results.refetch()}>Try again</Button>
    </div>
  );
  const { folders, files } = results.data;
  return (
    <div className="grid gap-5">
      <h1 className="mt-2.5 font-serif text-[30px] font-medium">Results for “{q}”</h1>
      {folders.length === 200 || files.length === 200 ? <p className="text-sm text-muted">Showing the first 200. Try a longer search.</p> : null}
      {folders.length === 0 && files.length === 0 ? <p className="text-sm text-muted">Nothing matches “{q}”</p> : null}
      <SelectionBar bucketId={bucketId} folderId={null} folders={folders} files={files} selection={selection} />
      <FolderCards bucketId={bucketId} folders={folders} />
      {files.length > 0 ? <FileTable bucketId={bucketId} files={files} selection={selection} searchResults /> : null}
    </div>
  );
}
