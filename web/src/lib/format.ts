const UNITS = ["B", "KB", "MB", "GB", "TB"] as const;

/** 1024 steps. One decimal above bytes ("38.2 GB", "4.0 MB"); bytes are whole ("512 B"). */
export function formatBytes(n: number): string {
  if (!Number.isFinite(n) || n <= 0) return "0 B";
  let i = Math.min(Math.max(0, Math.floor(Math.log(n) / Math.log(1024))), UNITS.length - 1);
  let v = n / 1024 ** i;
  // 1023.96 KB would round to "1024.0 KB": show it as 1.0 MB instead.
  if (i < UNITS.length - 1 && Number(v.toFixed(1)) >= 1024) {
    i += 1;
    v = n / 1024 ** i;
  }
  if (i === 0) return `${Math.round(v)} B`;
  return `${v.toFixed(1)} ${UNITS[i]}`;
}

const MONTHS = ["Jan", "Feb", "Mar", "Apr", "May", "Jun", "Jul", "Aug", "Sep", "Oct", "Nov", "Dec"];

/** "just now", "5 min ago", "3 h ago", "2 days ago", then "Mar 4" or "Mar 4, 2025". */
export function formatRelative(iso: string, now: Date = new Date()): string {
  const then = new Date(iso);
  const ms = now.getTime() - then.getTime();
  const min = Math.floor(ms / 60_000);
  if (min < 1) return "just now";
  if (min < 60) return `${min} min ago`;
  const h = Math.floor(min / 60);
  if (h < 24) return `${h} h ago`;
  const days = Math.floor(h / 24);
  if (days < 7) return `${days} ${days === 1 ? "day" : "days"} ago`;
  const date = `${MONTHS[then.getMonth()]} ${then.getDate()}`;
  return then.getFullYear() === now.getFullYear() ? date : `${date}, ${then.getFullYear()}`;
}

/** Seconds as "0:41", "12:05" or "1:02:03". */
export function formatDuration(seconds: number): string {
  const total = Math.max(0, Math.floor(Number.isFinite(seconds) ? seconds : 0));
  const h = Math.floor(total / 3600);
  const m = Math.floor((total % 3600) / 60);
  const s = String(total % 60).padStart(2, "0");
  return h > 0 ? `${h}:${String(m).padStart(2, "0")}:${s}` : `${m}:${s}`;
}
