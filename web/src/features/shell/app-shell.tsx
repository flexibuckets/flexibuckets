import { Outlet } from "@tanstack/react-router";
import { useEffect, useState } from "react";

import { Sidebar } from "./sidebar";
import { Topbar } from "./topbar";

export function AppShell() {
  const [open, setOpen] = useState(false);

  useEffect(() => {
    if (!open) return;
    const onKey = (e: KeyboardEvent) => e.key === "Escape" && setOpen(false);
    document.addEventListener("keydown", onKey);
    return () => document.removeEventListener("keydown", onKey);
  }, [open]);

  return (
    <div className="min-h-screen bg-bg text-fg min-[860px]:grid min-[860px]:grid-cols-[240px_minmax(0,1fr)]">
      <Sidebar className="sticky top-0 hidden h-screen min-[860px]:flex" />
      {open && (
        <div className="fixed inset-0 z-40 min-[860px]:hidden">
          <div className="absolute inset-0 bg-black/40" aria-hidden="true" onClick={() => setOpen(false)} />
          <Sidebar className="relative h-full" onNavigate={() => setOpen(false)} />
        </div>
      )}
      <div className="flex min-w-0 flex-col">
        <Topbar onOpenMenu={() => setOpen(true)} />
        <main className="px-4 pb-7 pt-2 min-[860px]:px-7">
          <Outlet />
        </main>
      </div>
    </div>
  );
}
