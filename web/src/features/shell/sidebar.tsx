import { useQuery } from "@tanstack/react-query";
import { Link } from "@tanstack/react-router";
import { Activity, BarChart3, Box, Folder, MoreHorizontal, Plus, Settings, Share2, Trash2, Upload, Users, type LucideIcon } from "lucide-react";

import { queryKeys } from "@/api/client";
import { listBuckets, type Bucket } from "@/api/buckets";
import { DropdownMenu, DropdownMenuContent, DropdownMenuItem, DropdownMenuTrigger } from "@/components/ui/dropdown-menu";
import { Logo } from "@/components/ui/logo";
import { useBucketDialogs } from "@/features/buckets/bucket-dialogs";
import { useCurrentBucketId } from "@/features/buckets/use-current-bucket";
import { cn } from "@/lib/utils";
import { StorageBar } from "./storage-bar";

const row = "flex items-center gap-2.5 rounded-ctl px-2.5 py-2 text-[14.5px] text-fg2";

type NavItem = { label: string; to: string; icon: LucideIcon; live: boolean };

// Unavailable sections keep their place until their screens arrive.
const NAV: NavItem[] = [
  { label: "Files", to: "/", icon: Folder, live: true },
  { label: "Shared", to: "/shared", icon: Share2, live: true },
  { label: "Upload links", to: "/upload-links", icon: Upload, live: true },
  { label: "Teams", to: "/teams", icon: Users, live: true },
  { label: "Activity", to: "/activity", icon: Activity, live: true },
  { label: "Storage", to: "/stats", icon: BarChart3, live: true },
];

function TrashLink({ onNavigate }: { onNavigate?: () => void }) {
  const bucketId = useCurrentBucketId();
  const style = cn(row, "hover:bg-fill-hover");
  const active = { className: "bg-hover font-bold !text-fg shadow-card [&_svg]:text-accent" };
  const label = <><Trash2 className="h-[18px] w-[18px]" />Trash</>;
  return bucketId ? (
    <Link to="/b/$bucketId/trash" params={{ bucketId }} onClick={onNavigate} className={style} activeProps={active}>
      {label}
    </Link>
  ) : (
    <Link to="/trash" onClick={onNavigate} className={style} activeProps={active}>{label}</Link>
  );
}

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

function BucketRow({ bucket, onNavigate }: { bucket: Bucket; onNavigate?: () => void }) {
  const { openEdit, openRemove, openResync } = useBucketDialogs();
  const owner = bucket.access.role === "owner";
  return (
    <li className="group relative">
      <Link
        to="/b/$bucketId"
        params={{ bucketId: bucket.id }}
        onClick={onNavigate}
        className={cn(row, "hover:bg-fill-hover", owner && "pr-10")}
        activeProps={{ className: "bg-hover font-bold !text-fg shadow-card [&_svg]:text-accent" }}
      >
        <Box className="h-[18px] w-[18px] shrink-0" />
        <span className="truncate">{bucket.name}</span>
      </Link>
      {owner ? (
        <DropdownMenu>
          <DropdownMenuTrigger asChild>
            <button
              type="button"
              aria-label={`Options for ${bucket.name}`}
              className="absolute right-1.5 top-1/2 grid h-7 w-7 -translate-y-1/2 place-items-center rounded-ctl text-muted hover:bg-fill-hover hover:text-fg focus-visible:opacity-100 focus-visible:outline-2 focus-visible:outline-accent data-[state=open]:opacity-100 min-[860px]:opacity-0 min-[860px]:group-hover:opacity-100"
            >
              <MoreHorizontal className="h-[18px] w-[18px]" />
            </button>
          </DropdownMenuTrigger>
          <DropdownMenuContent align="start">
            <DropdownMenuItem onSelect={() => openResync(bucket)}>Resync bucket</DropdownMenuItem>
            <DropdownMenuItem onSelect={() => openEdit(bucket)}>Edit</DropdownMenuItem>
            <DropdownMenuItem danger onSelect={() => openRemove(bucket)}>
              Remove
            </DropdownMenuItem>
          </DropdownMenuContent>
        </DropdownMenu>
      ) : null}
    </li>
  );
}

export function Sidebar({ onNavigate, className }: { onNavigate?: () => void; className?: string }) {
  const buckets = useQuery({ queryKey: queryKeys.buckets, queryFn: listBuckets });
  const { openConnect } = useBucketDialogs();
  return (
    <aside className={cn("flex w-60 flex-col gap-1 border-r border-line bg-side px-3.5 py-[18px]", className)}>
      <div className="px-2 pb-4 pt-1">
        <Logo />
      </div>
      <nav aria-label="Main" className="flex flex-col gap-1">
        {NAV.map((item) => (
          <NavLink key={item.label} item={item} onNavigate={onNavigate} />
        ))}
        <TrashLink onNavigate={onNavigate} />
      </nav>
      <div className="min-h-0 flex-1 overflow-y-auto">
        <div className="px-2.5 pb-1.5 pt-4 text-[13px] font-bold text-muted">Buckets</div>
        <ul className="flex flex-col gap-1">
          {buckets.data?.map((b) => (
            <BucketRow key={b.id} bucket={b} onNavigate={onNavigate} />
          ))}
          {buckets.data?.length === 0 && <li className="px-2.5 py-1 text-sm text-muted">No buckets yet</li>}
          <li>
            <button
              type="button"
              onClick={() => {
                onNavigate?.();
                openConnect();
              }}
              className={cn(row, "w-full hover:bg-fill-hover hover:text-fg")}
            >
              <Plus className="h-[18px] w-[18px]" />
              Connect bucket
            </button>
          </li>
        </ul>
      </div>
      <div className="mt-1">
        <NavLink item={{ to: "/settings", icon: Settings, label: "Settings", live: true }} onNavigate={onNavigate} />
      </div>
      <StorageBar />
    </aside>
  );
}
