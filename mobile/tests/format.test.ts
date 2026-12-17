import { formatSize } from "../src/domain/format";

describe("formatSize", () => {
  it("formats bytes and larger units like the web app", () => {
    expect(formatSize(0)).toBe("0 B");
    expect(formatSize(512)).toBe("512 B");
    expect(formatSize(1024)).toBe("1.0 KB");
    expect(formatSize(41016937267)).toBe("38.2 GB");
  });
});
