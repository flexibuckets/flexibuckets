const UNITS = ["B", "KB", "MB", "GB", "TB"] as const;

/** 1024 steps. One decimal under 10, none at or above 10. Bytes are always whole. */
export function formatBytes(n: number): string {
  if (!Number.isFinite(n) || n <= 0) return "0 B";
  let i = Math.min(Math.max(0, Math.floor(Math.log(n) / Math.log(1024))), UNITS.length - 1);
  let v = n / 1024 ** i;
  // 1023.7 KB would round to "1024 KB": show it as 1.0 MB instead.
  if (i < UNITS.length - 1 && Math.round(v) >= 1024) {
    i += 1;
    v = n / 1024 ** i;
  }
  if (i === 0) return `${Math.round(v)} B`;
  return `${v < 10 ? v.toFixed(1) : Math.round(v)} ${UNITS[i]}`;
}
