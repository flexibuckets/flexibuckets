import { useQuery, useQueryClient } from "@tanstack/react-query";
import { useNavigate } from "@tanstack/react-router";
import { toast } from "sonner";

import { logout, me } from "@/api/auth";
import { ApiError, queryKeys } from "@/api/client";
import { Avatar } from "@/components/ui/avatar";
import {
  DropdownMenu,
  DropdownMenuContent,
  DropdownMenuItem,
  DropdownMenuLabel,
  DropdownMenuSeparator,
  DropdownMenuTrigger,
} from "@/components/ui/dropdown-menu";

export function UserMenu() {
  const qc = useQueryClient();
  const navigate = useNavigate();
  // The guard already loaded this, so it never refetches here.
  const { data: user } = useQuery({ queryKey: queryKeys.me, queryFn: me, staleTime: Infinity });
  if (!user) return null;
  const display = user.name || user.email;

  async function signOut() {
    try {
      await logout();
    } catch (e) {
      // A 401 means the session is already gone, which is what we wanted.
      if (!(e instanceof ApiError && e.status === 401)) {
        toast.error(e instanceof Error ? e.message : "Couldn't sign out");
        return;
      }
    }
    // Mark the user gone first so the sign-in guard doesn't bounce back to /, then
    // leave the app before the cache is emptied so nothing refetches into a 401.
    qc.setQueryData(queryKeys.me, null);
    await navigate({ to: "/signin" });
    qc.clear();
  }

  return (
    <DropdownMenu>
      <DropdownMenuTrigger
        aria-label="Account menu"
        className="rounded-full focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-accent"
      >
        <Avatar name={display} src={user.image} />
      </DropdownMenuTrigger>
      <DropdownMenuContent align="end" className="min-w-56">
        <DropdownMenuLabel className="py-1">
          <div className="truncate text-sm text-fg">{display}</div>
          {user.name ? <div className="truncate text-[13px] font-normal text-muted">{user.email}</div> : null}
        </DropdownMenuLabel>
        <DropdownMenuSeparator />
        <DropdownMenuItem onSelect={() => void signOut()}>Sign out</DropdownMenuItem>
      </DropdownMenuContent>
    </DropdownMenu>
  );
}
