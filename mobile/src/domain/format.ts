const UNITS = ["B", "KB", "MB", "GB", "TB"] as const;

/** Same rule as the web app: 1024 steps, one decimal above bytes ("38.2 GB"), whole bytes ("512 B"). */
export function formatSize(n: number): string {
  if (!Number.isFinite(n) || n <= 0) return "0 B";
  let i = Math.min(Math.max(0, Math.floor(Math.log(n) / Math.log(1024))), UNITS.length - 1);
  let v = n / 1024 ** i;
  if (i < UNITS.length - 1 && Number(v.toFixed(1)) >= 1024) {
    i += 1;
    v = n / 1024 ** i;
  }
  if (i === 0) return `${Math.round(v)} B`;
  return `${v.toFixed(1)} ${UNITS[i]}`;
}

const MONTHS = ["Jan", "Feb", "Mar", "Apr", "May", "Jun", "Jul", "Aug", "Sep", "Oct", "Nov", "Dec"];

/** "Mar 4" or "Mar 4, 2025". */
export function formatDate(iso: string, now: Date = new Date()): string {
  const d = new Date(iso);
  if (Number.isNaN(d.getTime())) return "";
  const s = `${MONTHS[d.getMonth()]} ${d.getDate()}`;
  return d.getFullYear() === now.getFullYear() ? s : `${s}, ${d.getFullYear()}`;
}
