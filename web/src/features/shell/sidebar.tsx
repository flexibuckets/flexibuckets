import { useQuery } from "@tanstack/react-query";
import { Link } from "@tanstack/react-router";
import { Box, Folder, Settings, Share2, Trash2, Upload, Users, type LucideIcon } from "lucide-react";

import { queryKeys } from "@/api/client";
import { listBuckets } from "@/api/buckets";
import { Logo } from "@/components/ui/logo";
import { cn } from "@/lib/utils";
import { StorageBar } from "./storage-bar";

const row = "flex items-center gap-2.5 rounded-ctl px-2.5 py-2 text-[14.5px] text-fg2";

type NavItem = { label: string; to: string; icon: LucideIcon; live: boolean };

// Only Files exists in slice 1. The rest keep the final layout and arrive in later slices.
const NAV: NavItem[] = [
  { label: "Files", to: "/", icon: Folder, live: true },
  { label: "Shared", to: "/shared", icon: Share2, live: false },
  { label: "Upload links", to: "/upload-links", icon: Upload, live: false },
  { label: "Teams", to: "/teams", icon: Users, live: false },
  { label: "Trash", to: "/", icon: Trash2, live: false },
];

function NavLink({ item, onNavigate }: { item: NavItem; onNavigate?: () => void }) {
  const Icon = item.icon;
  if (!item.live) return <ComingSoon to={item.to} icon={Icon} label={item.label} />;
  return (
    <Link
      to={item.to}
      activeOptions={{ exact: true }}
      onClick={onNavigate}
      className={cn(row, "hover:bg-fill-hover")}
      activeProps={{ className: "bg-hover font-bold !text-fg shadow-card [&_svg]:text-accent" }}
    >
      <Icon className="h-[18px] w-[18px]" />
      {item.label}
    </Link>
  );
}

function ComingSoon({ to, icon: Icon, label }: { to: string; icon: LucideIcon; label: string }) {
  return (
    <Link
      to={to}
      aria-disabled="true"
      title="Coming soon"
      onClick={(e) => e.preventDefault()}
      className={cn(row, "cursor-not-allowed opacity-60")}
    >
      <Icon className="h-[18px] w-[18px]" />
      {label}
    </Link>
  );
}

export function Sidebar({ onNavigate, className }: { onNavigate?: () => void; className?: string }) {
  const buckets = useQuery({ queryKey: queryKeys.buckets, queryFn: listBuckets });
  return (
    <aside className={cn("flex w-60 flex-col gap-1 border-r border-line bg-side px-3.5 py-[18px]", className)}>
      <div className="px-2 pb-4 pt-1">
        <Logo />
      </div>
      <nav aria-label="Main" className="flex flex-col gap-1">
        {NAV.map((item) => (
          <NavLink key={item.label} item={item} onNavigate={onNavigate} />
        ))}
      </nav>
      <div className="min-h-0 flex-1 overflow-y-auto">
      <div className="px-2.5 pb-1.5 pt-4 text-[13px] font-bold text-muted">Buckets</div>
      <ul className="flex flex-col gap-1">
        {buckets.data?.map((b) => (
          <li key={b.id} className={row}>
            <Box className="h-[18px] w-[18px]" />
            <span className="truncate">{b.name}</span>
          </li>
        ))}
        {buckets.data?.length === 0 && <li className="px-2.5 py-1 text-sm text-muted">No buckets yet</li>}
      </ul>
      </div>
      <div className="mt-1">
        <ComingSoon to="/settings" icon={Settings} label="Settings" />
      </div>
      <StorageBar />
    </aside>
  );
}
