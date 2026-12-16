import { safeNext } from "./safe-next";

describe("safeNext", () => {
  it("only lets same-site paths through", () => {
    expect(safeNext("/b/1?folder=2")).toBe("/b/1?folder=2");
    for (const bad of ["//evil.com", "/\\evil.com", "https://evil.com", "javascript:alert(1)", "", 5, undefined, "/\t/evil.com"]) {
      expect(safeNext(bad)).toBe("/");
    }
  });
});
