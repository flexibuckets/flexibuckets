import { describe, expect, it, vi } from "vitest";
import { collectEntries, planFolders, uploadEntries } from "./entries";

const file = (name: string) => new File(["x"], name);

type FakeEntry = {
  isFile: boolean;
  isDirectory: boolean;
  name: string;
  file?: (cb: (f: File) => void) => void;
  createReader?: () => { readEntries: (cb: (e: FakeEntry[]) => void) => void };
};

const fileEntry = (name: string): FakeEntry => ({
  isFile: true,
  isDirectory: false,
  name,
  file: (cb) => cb(file(name)),
});

/** A directory whose children arrive in batches of `batch`, then an empty batch. */
const dirEntry = (name: string, children: FakeEntry[], batch = 100): FakeEntry => ({
  isFile: false,
  isDirectory: true,
  name,
  createReader: () => {
    let at = 0;
    return {
      readEntries: (cb) => {
        const out = children.slice(at, at + batch);
        at += batch;
        cb(out);
      },
    };
  },
});

/** Array-like, as a real DataTransferItemList is (it is not an Array). */
const items = (...entries: FakeEntry[]) =>
  Object.assign(
    { length: entries.length },
    entries.map((e) => ({ kind: "file", webkitGetAsEntry: () => e, getAsFile: () => null })),
  ) as unknown as DataTransferItemList;

describe("collectEntries", () => {
  it("walks dropped directories into relative paths", async () => {
    const tree = dirEntry("a", [dirEntry("b", [fileEntry("c.txt")]), fileEntry("d.txt")]);
    const got = await collectEntries(items(tree, fileEntry("top.txt")));
    expect(got.map((e) => e.relPath).sort()).toEqual(["a/b/c.txt", "a/d.txt", "top.txt"]);
  });

  it("reads every batch of readEntries", async () => {
    const kids = Array.from({ length: 5 }, (_, i) => fileEntry(`f${i}.txt`));
    const got = await collectEntries(items(dirEntry("big", kids, 2)));
    expect(got).toHaveLength(5);
    expect(got.map((e) => e.relPath)).toContain("big/f4.txt");
  });

  it("uses webkitRelativePath from a folder input and the bare name otherwise", async () => {
    const withPath = file("c.txt");
    Object.defineProperty(withPath, "webkitRelativePath", { value: "a/b/c.txt" });
    const got = await collectEntries([withPath, file("loose.txt")]);
    expect(got.map((e) => e.relPath)).toEqual(["a/b/c.txt", "loose.txt"]);
  });
});

describe("planFolders", () => {
  it("lists each parent path once, shortest first", () => {
    const entries = [
      { file: file("c.txt"), relPath: "a/b/c.txt" },
      { file: file("d.txt"), relPath: "a/d.txt" },
      { file: file("e.txt"), relPath: "e.txt" },
    ];
    expect(planFolders(entries)).toEqual(["a", "a/b"]);
  });
});

describe("uploadEntries", () => {
  it("creates each folder path once and sends files to the right folder ids", async () => {
    const createFolderPath = vi.fn(async (_b: string, path: string) => ({ id: `id:${path}` }));
    const add = vi.fn();
    const invalidate = vi.fn();
    const entries = [
      { file: file("c.txt"), relPath: "a/b/c.txt" },
      { file: file("d.txt"), relPath: "a/d.txt" },
      { file: file("e.txt"), relPath: "e.txt" },
    ];
    await uploadEntries("b1", "root", entries, { createFolderPath: createFolderPath as never, add, invalidate });
    expect(createFolderPath.mock.calls.map((c) => c.slice(0, 3))).toEqual([
      ["b1", "a", "root"],
      ["b1", "a/b", "root"],
    ]);
    const sent = add.mock.calls[0][0] as { file: File; bucketId: string; folderId: string | null }[];
    expect(sent.map((s) => [s.file.name, s.folderId])).toEqual([
      ["c.txt", "id:a/b"],
      ["d.txt", "id:a"],
      ["e.txt", "root"],
    ]);
  });

  it("refreshes the target listing so the new folders show up", async () => {
    const invalidate = vi.fn();
    await uploadEntries("b1", "root", [{ file: file("c.txt"), relPath: "a/c.txt" }], {
      createFolderPath: (async () => ({ id: "fa" })) as never,
      add: vi.fn(),
      invalidate,
    });
    expect(invalidate).toHaveBeenCalledWith("b1", "root");
  });

  it("does not touch listings when no folders are created", async () => {
    const invalidate = vi.fn();
    await uploadEntries("b1", null, [{ file: file("c.txt"), relPath: "c.txt" }], {
      createFolderPath: vi.fn() as never,
      add: vi.fn(),
      invalidate,
    });
    expect(invalidate).not.toHaveBeenCalled();
  });
});
