import { checkServerAddress } from "../src/domain/address";

describe("checkServerAddress", () => {
  it("normalises origin", () => {
    expect(checkServerAddress("HTTPS://Files.Example.com/")).toEqual({
      ok: true,
      origin: "https://files.example.com",
      insecure: false,
    });
  });
  it("treats a missing scheme as https", () => {
    expect(checkServerAddress("files.example.com")).toEqual({
      ok: true,
      origin: "https://files.example.com",
      insecure: false,
    });
  });
  it("allows http on a private IP", () => {
    expect(checkServerAddress("http://192.168.1.20:3000")).toEqual({
      ok: true,
      origin: "http://192.168.1.20:3000",
      insecure: true,
    });
  });
  it("allows http on .local", () => {
    const r = checkServerAddress("http://nas.local");
    expect(r.ok).toBe(true);
    if (r.ok) expect(r.insecure).toBe(true);
  });
  it("rejects http on public hosts", () => {
    expect(checkServerAddress("http://example.com")).toEqual({
      ok: false,
      error: "Use https:// for servers outside your home network",
    });
  });
  it("drops path and query", () => {
    const r = checkServerAddress("https://files.example.com/app?x=1");
    expect(r.ok && r.origin).toBe("https://files.example.com");
  });
  it("rejects other schemes and empty input", () => {
    expect(checkServerAddress("ftp://x").ok).toBe(false);
    expect(checkServerAddress("").ok).toBe(false);
  });
});
