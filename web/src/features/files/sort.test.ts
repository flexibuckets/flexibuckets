import { sortItems } from "./sort";

const item = (id: string, name: string, size = 0, updatedAt = "2026-01-01T00:00:00Z") => ({ id, name, size, updatedAt });

describe("sortItems", () => {
  it("orders names naturally, so file10 comes after file2", () => {
    const out = sortItems([item("1", "file10"), item("2", "file2"), item("3", "File1")], "name", "asc");
    expect(out.map((i) => i.name)).toEqual(["File1", "file2", "file10"]);
  });

  it("sorts size descending across a long list", () => {
    const items = Array.from({ length: 6000 }, (_, i) => item(`id${i}`, `f${i}`, (i * 7919) % 6001));
    const out = sortItems(items, "size", "desc");
    expect(out[0].size).toBe(Math.max(...items.map((i) => i.size)));
    for (let i = 1; i < out.length; i++) expect(out[i - 1].size).toBeGreaterThanOrEqual(out[i].size);
  });

  it("sorts by modified time", () => {
    const out = sortItems(
      [item("1", "a", 0, "2026-01-02T00:00:00Z"), item("2", "b", 0, "2026-03-01T00:00:00Z")],
      "modified",
      "desc",
    );
    expect(out.map((i) => i.id)).toEqual(["2", "1"]);
  });

  it("falls back to id when names are equal, and does not mutate the input", () => {
    const input = [item("b", "same"), item("a", "same")];
    expect(sortItems(input, "name", "desc").map((i) => i.id)).toEqual(["a", "b"]);
    expect(input[0].id).toBe("b");
  });

  it("breaks size ties by name", () => {
    const out = sortItems([item("1", "z", 5), item("2", "a", 5)], "size", "desc");
    expect(out.map((i) => i.name)).toEqual(["a", "z"]);
  });
});
