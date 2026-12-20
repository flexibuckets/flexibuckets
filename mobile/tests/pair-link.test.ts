import { parsePairLink } from "../src/domain/pair-link";

describe("parsePairLink", () => {
  it("round-trips the web link", () => {
    const link = `flexibuckets://pair?server=${encodeURIComponent("https://files.example.com")}&code=${encodeURIComponent("ab-c_d")}`;
    expect(parsePairLink(link)).toEqual({ server: "https://files.example.com", code: "ab-c_d" });
  });
  it("rejects other schemes", () => {
    expect(parsePairLink("https://pair?server=https%3A%2F%2Fx.com&code=a")).toBeNull();
  });
  it("rejects a missing code or server", () => {
    expect(parsePairLink("flexibuckets://pair?server=https%3A%2F%2Fx.com")).toBeNull();
    expect(parsePairLink("flexibuckets://pair?code=abc")).toBeNull();
  });
});
