import { Loader2 } from "lucide-react";
import { useRef, useState, type RefObject } from "react";

import { ApiError } from "@/api/client";
import { Button } from "@/components/ui/button";
import { Dialog, DialogContent, DialogFooter, DialogTitle } from "@/components/ui/dialog";
import { Field } from "@/components/ui/field";
import { Input } from "@/components/ui/input";

export type RenameTarget = { kind: "file" | "folder"; name: string };

type Props = {
  target: RenameTarget;
  open: boolean;
  onOpenChange: (open: boolean) => void;
  onRename: (name: string) => Promise<void>;
};

export const takenMessage = (kind: "file" | "folder", name: string) =>
  `There's already a ${kind} named ${name} here.`;

export function RenameDialog({ target, open, onOpenChange, onRename }: Props) {
  const input = useRef<HTMLInputElement>(null);
  return (
    <Dialog open={open} onOpenChange={onOpenChange}>
      <DialogContent
        aria-describedby={undefined}
        onOpenAutoFocus={(e) => {
          // Focus the name and select it up to the extension, instead of selecting everything.
          e.preventDefault();
          const el = input.current;
          if (!el) return;
          el.focus();
          const dot = target.kind === "file" ? target.name.lastIndexOf(".") : -1;
          el.setSelectionRange(0, dot > 0 ? dot : target.name.length);
        }}
      >
        <RenameForm target={target} input={input} onRename={onRename} onDone={() => onOpenChange(false)} />
      </DialogContent>
    </Dialog>
  );
}

function RenameForm({
  target,
  input,
  onRename,
  onDone,
}: Pick<Props, "target" | "onRename"> & { input: RefObject<HTMLInputElement | null>; onDone: () => void }) {
  const [name, setName] = useState(target.name);
  const [pending, setPending] = useState(false);
  const [error, setError] = useState<string | null>(null);

  async function submit() {
    const trimmed = name.trim();
    if (!trimmed) {
      setError("Give it a name.");
      return;
    }
    if (trimmed === target.name) {
      onDone();
      return;
    }
    setPending(true);
    setError(null);
    try {
      await onRename(trimmed);
      onDone();
    } catch (e) {
      if (e instanceof ApiError && e.code === "name_taken") setError(takenMessage(target.kind, trimmed));
      else setError(e instanceof ApiError ? e.message : "Can't reach the server. Check your connection.");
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
      <DialogTitle>Rename {target.kind}</DialogTitle>
      <Field label="Name" error={error}>
        <Input
          ref={input}
          value={name}
          disabled={pending}
          onChange={(e) => setName(e.target.value)}
        />
      </Field>
      <DialogFooter>
        <Button type="button" variant="secondary" disabled={pending} onClick={onDone}>
          Cancel
        </Button>
        <Button type="submit" disabled={pending}>
          {pending ? <Loader2 aria-hidden="true" className="h-4 w-4 animate-spin" /> : null}
          Rename
        </Button>
      </DialogFooter>
    </form>
  );
}
