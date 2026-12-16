import { formatBytes } from "./format";

describe("formatBytes", () => {
  it("formats the documented cases", () => {
    expect(formatBytes(0)).toBe("0 B");
    expect(formatBytes(1536)).toBe("1.5 KB");
    expect(formatBytes(38.2 * 1024 ** 3)).toBe("38 GB");
    expect(formatBytes(4.2 * 1024 ** 2)).toBe("4.2 MB");
  });
  it("keeps bytes whole and moves up a unit instead of showing 1024", () => {
    expect(formatBytes(5)).toBe("5 B");
    expect(formatBytes(512)).toBe("512 B");
    expect(formatBytes(0.5)).toBe("1 B");
    expect(formatBytes(1024 * 1023.9)).toBe("1.0 MB");
  });
  it("caps at TB and survives bad input", () => {
    expect(formatBytes(2048 * 1024 ** 4)).toBe("2048 TB");
    expect(formatBytes(-5)).toBe("0 B");
    expect(formatBytes(Number.NaN)).toBe("0 B");
  });
});
