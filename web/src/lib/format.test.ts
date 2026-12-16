import { formatBytes, formatDuration, formatRelative } from "./format";

describe("formatBytes", () => {
  it("always shows one decimal above bytes", () => {
    expect(formatBytes(0)).toBe("0 B");
    expect(formatBytes(1536)).toBe("1.5 KB");
    expect(formatBytes(38.2 * 1024 ** 3)).toBe("38.2 GB");
    expect(formatBytes(4 * 1024 ** 2)).toBe("4.0 MB");
    expect(formatBytes(812 * 1024 ** 2)).toBe("812.0 MB");
  });
  it("keeps bytes whole and moves up a unit instead of showing 1024", () => {
    expect(formatBytes(5)).toBe("5 B");
    expect(formatBytes(512)).toBe("512 B");
    expect(formatBytes(0.5)).toBe("1 B");
    expect(formatBytes(1023.96 * 1024)).toBe("1.0 MB");
  });
  it("caps at TB and survives bad input", () => {
    expect(formatBytes(2048 * 1024 ** 4)).toBe("2048.0 TB");
    expect(formatBytes(-5)).toBe("0 B");
    expect(formatBytes(Number.NaN)).toBe("0 B");
  });
});

describe("formatRelative", () => {
  const now = new Date("2026-12-16T12:00:00Z");
  const ago = (ms: number) => new Date(now.getTime() - ms).toISOString();
  it("buckets by age", () => {
    expect(formatRelative(ago(30_000), now)).toBe("just now");
    expect(formatRelative(ago(5 * 60_000), now)).toBe("5 min ago");
    expect(formatRelative(ago(3 * 3_600_000), now)).toBe("3 h ago");
    expect(formatRelative(ago(2 * 86_400_000), now)).toBe("2 days ago");
  });
  it("uses a date after a week", () => {
    expect(formatRelative(new Date(2026, 2, 4, 12).toISOString(), now)).toBe("Mar 4");
    expect(formatRelative(new Date(2025, 2, 4, 12).toISOString(), now)).toBe("Mar 4, 2025");
  });
});

describe("formatDuration", () => {
  it("formats m:ss and h:mm:ss", () => {
    expect(formatDuration(41)).toBe("0:41");
    expect(formatDuration(725)).toBe("12:05");
    expect(formatDuration(3723)).toBe("1:02:03");
  });
});
