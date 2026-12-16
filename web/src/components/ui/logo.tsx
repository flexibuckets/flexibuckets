import { cn } from "@/lib/utils";

export function BucketMark({ className }: { className?: string }) {
  return (
    <span
      aria-hidden="true"
      className={cn("grid h-7 w-7 place-items-center rounded-ctl bg-accent text-on-accent", className)}
    >
      <svg viewBox="0 0 24 24" width="16" height="16" fill="none" stroke="currentColor" strokeWidth="2" strokeLinecap="round" strokeLinejoin="round">
        <ellipse cx="12" cy="6" rx="8" ry="3" />
        <path d="M4 6l2 12c.2 1.7 2.8 3 6 3s5.8-1.3 6-3l2-12" />
      </svg>
    </span>
  );
}

export function Logo({ className }: { className?: string }) {
  return (
    <span className={cn("inline-flex items-center gap-2.5 text-fg", className)}>
      <BucketMark />
      <span className="font-serif text-lg font-semibold tracking-tight">FlexiBuckets</span>
    </span>
  );
}
