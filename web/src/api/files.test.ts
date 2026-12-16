import { afterEach, beforeEach, expect, it, vi } from "vitest";
import { ApiError } from "./client";
import { deleteFolder, listAllItems, moveFile, renameFile, type FileItem } from "./files";
import { canDeleteFile, canDeleteFolder, canWrite } from "./buckets";

const fetchMock = vi.fn();

function json(status: number, body: unknown) {
  return new Response(JSON.stringify(body), {
    status,
    headers: { "Content-Type": "application/json" },
  });
}
const file = (id: string) => ({ id }) as FileItem;

beforeEach(() => {
  fetchMock.mockReset();
  vi.stubGlobal("fetch", fetchMock);
});
afterEach(() => vi.unstubAllGlobals());

it("listAllItems follows next across pages and keeps page-1 folders", async () => {
  const base = { bucket: { id: "b" }, folder: null, path: [] };
  fetchMock
    .mockResolvedValueOnce(json(200, { ...base, folders: [{ id: "f1" }], files: [file("1")], next: "c1" }))
    .mockResolvedValueOnce(json(200, { ...base, folders: [], files: [file("2")], next: "c2" }))
    .mockResolvedValueOnce(json(200, { ...base, folders: [], files: [file("3")], next: "" }));
  const out = await listAllItems("b", "fold");
  expect(out.files.map((f) => f.id)).toEqual(["1", "2", "3"]);
  expect(out.folders.map((f) => f.id)).toEqual(["f1"]);
  expect(fetchMock).toHaveBeenCalledTimes(3);
  expect(fetchMock.mock.calls[0][0]).toBe("/api/v2/buckets/b/items?folderId=fold&limit=2000");
  expect(fetchMock.mock.calls[1][0]).toBe("/api/v2/buckets/b/items?folderId=fold&limit=2000&cursor=c1");
});

it("moveFile to root sends exactly folderId null", async () => {
  fetchMock.mockResolvedValue(json(200, { file: file("1") }));
  await moveFile("1", null);
  const [url, init] = fetchMock.mock.calls[0];
  expect(url).toBe("/api/v2/files/1");
  expect(init.method).toBe("PATCH");
  expect(init.body).toBe('{"folderId":null}');
});

it("renameFile sends only the name", async () => {
  fetchMock.mockResolvedValue(json(200, { file: file("1") }));
  await renameFile("1", "a");
  expect(fetchMock.mock.calls[0][1].body).toBe('{"name":"a"}');
});

it("deleteFolder resolves a 207 instead of throwing", async () => {
  const result = { trashed: true, deletedFiles: 1, deletedFolders: 0, failed: [{ id: "x", path: "p", error: "e" }] };
  fetchMock.mockResolvedValue(json(207, result));
  await expect(deleteFolder("f", { permanent: true })).resolves.toEqual({ status: 207, result });
  expect(fetchMock.mock.calls[0][0]).toBe("/api/v2/folders/f?permanent=1");
});

it("a 409 name_taken carries existingId in extra", async () => {
  fetchMock.mockResolvedValue(json(409, { error: "taken", code: "name_taken", existingId: "abc" }));
  const err = await renameFile("1", "a").catch((e) => e);
  expect(err).toBeInstanceOf(ApiError);
  expect(err.code).toBe("name_taken");
  expect(err.extra.existingId).toBe("abc");
});

it("permission matrix", () => {
  const mine = { uploadedById: "me" };
  const theirs = { uploadedById: "other" };
  const acc = (permission: "READ_ONLY" | "READ_WRITE" | "FULL_ACCESS") => ({ permission });
  expect(canDeleteFile(acc("READ_ONLY"), mine, "me")).toBe(false);
  expect(canDeleteFile(acc("READ_WRITE"), mine, "me")).toBe(true);
  expect(canDeleteFile(acc("READ_WRITE"), theirs, "me")).toBe(false);
  expect(canDeleteFile(acc("FULL_ACCESS"), theirs, "me")).toBe(true);
  expect(canDeleteFolder(acc("READ_WRITE"))).toBe(false);
  expect(canDeleteFolder(acc("FULL_ACCESS"))).toBe(true);
  expect(canWrite("READ_ONLY")).toBe(false);
  expect(canWrite("READ_WRITE")).toBe(true);
});
