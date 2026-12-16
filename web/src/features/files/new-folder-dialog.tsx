import { useQueryClient } from "@tanstack/react-query";
import { Loader2 } from "lucide-react";
import { useState } from "react";
import { toast } from "sonner";

import { ApiError, queryKeys } from "@/api/client";
import { createFolder } from "@/api/files";
import { Button } from "@/components/ui/button";
import { Dialog, DialogContent, DialogFooter, DialogTitle } from "@/components/ui/dialog";
import { Field } from "@/components/ui/field";
import { Input } from "@/components/ui/input";

type Props = { bucketId: string; parentId: string | null; open: boolean; onOpenChange: (open: boolean) => void };

export function NewFolderDialog({ bucketId, parentId, open, onOpenChange }: Props) {
  return (
    <Dialog open={open} onOpenChange={onOpenChange}>
      <DialogContent aria-describedby={undefined}>
        <NewFolderForm bucketId={bucketId} parentId={parentId} onDone={() => onOpenChange(false)} />
      </DialogContent>
    </Dialog>
  );
}

function NewFolderForm({ bucketId, parentId, onDone }: { bucketId: string; parentId: string | null; onDone: () => void }) {
  const queryClient = useQueryClient();
  const [name, setName] = useState("");
  const [pending, setPending] = useState(false);
  const [error, setError] = useState<string | null>(null);

  async function submit() {
    const trimmed = name.trim();
    if (!trimmed) {
      setError("Give the folder a name.");
      return;
    }
    setPending(true);
    setError(null);
    try {
      await createFolder(bucketId, { name: trimmed, parentId });
      await queryClient.invalidateQueries({ queryKey: queryKeys.items(bucketId, parentId) });
      toast.success(`Created ${trimmed}`);
      onDone();
    } catch (e) {
      setError(e instanceof ApiError ? e.message : "Can't reach the server. Check your connection.");
    } finally {
      setPending(false);
    }
  }

  return (
    <form
      className="grid gap-4"
      onSubmit={(e) => {
        e.preventDefault();
        if (!pending) void submit();
      }}
    >
      <DialogTitle>New folder</DialogTitle>
      <Field label="Folder name" error={error}>
        <Input autoFocus value={name} disabled={pending} onChange={(e) => setName(e.target.value)} />
      </Field>
      <DialogFooter>
        <Button type="button" variant="secondary" disabled={pending} onClick={onDone}>
          Cancel
        </Button>
        <Button type="submit" disabled={pending}>
          {pending ? <Loader2 aria-hidden="true" className="h-4 w-4 animate-spin" /> : null}
          Create folder
        </Button>
      </DialogFooter>
    </form>
  );
}
