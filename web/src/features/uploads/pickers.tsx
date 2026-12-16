import { File as FileIcon, Folder, Upload } from "lucide-react";
import { useRef } from "react";
import { toast } from "sonner";

import { Button } from "@/components/ui/button";
import { DropdownMenu, DropdownMenuContent, DropdownMenuItem, DropdownMenuTrigger } from "@/components/ui/dropdown-menu";
import { ApiError } from "@/api/client";
import { collectEntries, uploadEntries } from "./entries";

/** Queue what was picked or dropped into a folder, reporting a failed folder create. */
export async function startUploads(bucketId: string, folderId: string | null, items: DataTransferItemList | File[]) {
  try {
    await uploadEntries(bucketId, folderId, await collectEntries(items));
  } catch (e) {
    toast.error(e instanceof ApiError ? e.message : "Can't reach the server. Check your connection.");
  }
}

/** The topbar Upload button: a menu offering Files or Folder, each backed by a hidden input. */
export function UploadMenu({ bucketId, folderId }: { bucketId: string; folderId: string | null }) {
  const filesRef = useRef<HTMLInputElement>(null);
  const folderRef = useRef<HTMLInputElement>(null);

  function onPicked(input: HTMLInputElement) {
    const files = Array.from(input.files ?? []);
    input.value = "";
    if (files.length > 0) void startUploads(bucketId, folderId, files);
  }

  return (
    <>
      <input
        ref={filesRef}
        type="file"
        multiple
        hidden
        data-testid="pick-files"
        onChange={(e) => onPicked(e.currentTarget)}
      />
      <input
        ref={folderRef}
        type="file"
        hidden
        data-testid="pick-folder"
        // webkitdirectory is not in React's typings.
        {...{ webkitdirectory: "" }}
        onChange={(e) => onPicked(e.currentTarget)}
      />
      <DropdownMenu>
        <DropdownMenuTrigger asChild>
          <Button aria-label="Upload">
            <Upload className="h-[18px] w-[18px]" />
            <span className="max-[640px]:hidden">Upload</span>
          </Button>
        </DropdownMenuTrigger>
        <DropdownMenuContent align="end">
          <DropdownMenuItem onSelect={() => filesRef.current?.click()}>
            <FileIcon className="h-4 w-4" />
            Files
          </DropdownMenuItem>
          <DropdownMenuItem onSelect={() => folderRef.current?.click()}>
            <Folder className="h-4 w-4" />
            Folder
          </DropdownMenuItem>
        </DropdownMenuContent>
      </DropdownMenu>
    </>
  );
}
