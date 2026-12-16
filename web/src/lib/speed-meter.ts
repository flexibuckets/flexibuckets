const WINDOW_MS = 5000;

/** Moving-average transfer speed over about the last 5 seconds. Pass `now` (ms) to inject a clock. */
export class SpeedMeter {
  private samples: { t: number; bytes: number }[] = [];

  /** Start (or restart) measuring from `bytes` already sent. */
  reset(bytes = 0, now = Date.now()): void {
    this.samples = [{ t: now, bytes }];
  }

  add(bytes: number, now = Date.now()): void {
    this.samples.push({ t: now, bytes });
    // Keep one sample at or before the window start as the anchor.
    while (this.samples.length > 2 && this.samples[1].t <= now - WINDOW_MS) this.samples.shift();
  }

  /** Bytes per second; 0 when there is not enough data. */
  speed(): number {
    const first = this.samples[0];
    const last = this.samples[this.samples.length - 1];
    if (!first || last.t <= first.t) return 0;
    return Math.max(0, last.bytes - first.bytes) * 1000 / (last.t - first.t);
  }

  /** Whole seconds to send `remaining` bytes at the current speed, or null if unknown. */
  eta(remaining: number): number | null {
    const s = this.speed();
    return s > 0 ? Math.ceil(Math.max(0, remaining) / s) : null;
  }
}
