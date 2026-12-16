import * as Dialog from "@radix-ui/react-dialog";
import { Outlet } from "@tanstack/react-router";
import { X } from "lucide-react";
import { useEffect, useRef, useState } from "react";

import { BackupBanner } from "@/features/devices/backup-progress";
import { UploadCard } from "@/features/uploads/upload-card";
import { BucketDialogsProvider } from "@/features/buckets/bucket-dialogs";
import { Sidebar } from "./sidebar";
import { Topbar } from "./topbar";

export function AppShell() {
  const [open, setOpen] = useState(false);
  const menuRef = useRef<HTMLButtonElement>(null);

  // Widening past the breakpoint shows the fixed sidebar, so the overlay must not linger.
  useEffect(() => {
    if (typeof window.matchMedia !== "function") return;
    const mq = window.matchMedia("(min-width: 860px)");
    const onChange = (e: MediaQueryListEvent) => e.matches && setOpen(false);
    mq.addEventListener("change", onChange);
    return () => mq.removeEventListener("change", onChange);
  }, []);

  return (
    <BucketDialogsProvider>
    <div className="min-h-screen bg-bg text-fg min-[860px]:grid min-[860px]:grid-cols-[240px_minmax(0,1fr)]">
      <Sidebar className="sticky top-0 hidden h-screen min-[860px]:flex" />
      <Dialog.Root open={open} onOpenChange={setOpen}>
        <Dialog.Portal>
          <Dialog.Overlay className="fixed inset-0 z-40 bg-black/40 min-[860px]:hidden" />
          <Dialog.Content
            aria-describedby={undefined}
            // There is no Dialog.Trigger (the button lives in the topbar), so restore focus by hand.
            onCloseAutoFocus={(e) => {
              e.preventDefault();
              menuRef.current?.focus();
            }}
            className="fixed inset-y-0 left-0 z-50 flex min-[860px]:hidden"
          >
            <Dialog.Title className="sr-only">Menu</Dialog.Title>
            <Sidebar className="h-full" onNavigate={() => setOpen(false)} />
            <Dialog.Close
              aria-label="Close menu"
              className="absolute right-2 top-3 grid h-8 w-8 place-items-center rounded-ctl text-fg2 hover:bg-fill-hover focus-visible:outline-2 focus-visible:outline-accent"
            >
              <X className="h-[18px] w-[18px]" />
            </Dialog.Close>
          </Dialog.Content>
        </Dialog.Portal>
      </Dialog.Root>
      <div className="flex min-w-0 flex-col">
        <Topbar menuRef={menuRef} onOpenMenu={() => setOpen(true)} />
        <BackupBanner />
        <main className="px-4 pb-7 pt-2 min-[860px]:px-7">
          <Outlet />
        </main>
      </div>
    </div>
    <UploadCard />
    </BucketDialogsProvider>
  );
}
