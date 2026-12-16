import { afterEach, beforeEach, expect, it, vi } from "vitest";
import { ApiError } from "./client";
import { createFolderPath, deleteFolder, listAllItems, moveFile, renameFile, searchBucket, type FileItem } from "./files";
import { applyCors, canDeleteFile, canDeleteFolder, canWrite, createBucket } from "./buckets";
import { listAllTrash, emptyTrash } from "./trash";
import { signParts } from "./uploads";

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

it("encodes IDs and search text and creates folder paths", async () => {
  fetchMock.mockResolvedValueOnce(json(200, { files: [], folders: [] }))
    .mockResolvedValueOnce(json(201, { folder: { id: "f" }, created: 2 }));
  await searchBucket("a/b", "a & b");
  await createFolderPath("a/b", "one/two", null);
  expect(fetchMock.mock.calls[0][0]).toBe("/api/v2/buckets/a%2Fb/search?q=a%20%26%20b");
  expect(fetchMock.mock.calls[1][0]).toBe("/api/v2/buckets/a%2Fb/folders");
  expect(fetchMock.mock.calls[1][1].body).toBe('{"path":"one/two","parentId":null}');
});

it("passes cancellation through trash pages and handles partial empty results", async () => {
  const signal = new AbortController().signal;
  const page = { bucket: { id: "b" }, items: [], next: "" };
  fetchMock.mockResolvedValueOnce(json(200, { ...page, next: "next/page" }))
    .mockResolvedValueOnce(json(200, page))
    .mockResolvedValueOnce(json(207, { failed: [{ id: "x" }], truncated: false }));
  await listAllTrash("b", signal);
  expect(fetchMock.mock.calls[1][0]).toContain("cursor=next%2Fpage");
  expect(fetchMock.mock.calls[1][1].signal).toBe(signal);
  expect((await emptyTrash("b")).status).toBe(207);
});

it("creates buckets, applies CORS, and signs multipart parts", async () => {
  fetchMock.mockResolvedValueOnce(json(201, { bucket: { id: "b" }, cors: { applied: false } }))
    .mockResolvedValueOnce(json(200, { applied: true }))
    .mockResolvedValueOnce(json(200, { upload: { id: "u" } }));
  await createBucket({ bucket: "b", endpoint: "https://s3.test", accessKey: "a", secretKey: "s" });
  expect(await applyCors("b")).toEqual({ applied: true });
  await signParts("u", [2, 3]);
  expect(fetchMock.mock.calls[2][1].body).toBe('{"parts":[2,3]}');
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
