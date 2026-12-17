import { ApiError, createClient, type Client } from "../src/api/client";
import { relativePath, uploadCopy, validFolder, writableAt, type Source } from "../src/domain/transfers";
import { previewKind } from "../src/domain/preview";

const source: Source = {
  uri: "content://fixture/doc", name: "demo.txt", type: "text/plain", modified: 123, size: 13, directory: false,
};
const job = { source, bucket: "test", path: "Photos/demo.txt" };
const single = { id: "up", url: "put", mode: "single", size: 13, replace: false };
function setup() {
  const api = {
    startCopy: jest.fn().mockResolvedValue(single),
    startUpload: jest.fn().mockResolvedValue({ ...single, replace: true }),
    complete: jest.fn().mockResolvedValue({ name: "demo (1).txt" }),
    sign: jest.fn().mockResolvedValue({ ...single, url: "fresh" }),
    status: jest.fn(),
  };
  const callbacks = {
    check: jest.fn(), progress: jest.fn(), checkpoint: jest.fn(),
    stat: jest.fn().mockResolvedValue(source), put: jest.fn().mockResolvedValue(200),
  };
  return { api, client: api as unknown as Client, callbacks };
}

test("preview and safe copies use their own routes, with paging on listings", async () => {
  const send = jest.fn(async (_url: string, _init: RequestInit) => new Response("{}"));
  const client = createClient("https://x.test", "test", send as unknown as typeof fetch);
  await client.preview("a/b");
  await client.startCopy("test", "demo.txt", 13, "text/plain");
  await client.list("test", "folder", "cursor", 40);
  expect(send.mock.calls.map(c => c[0])).toEqual([
    "https://x.test/api/v2/device/browse/files/a%2Fb/preview",
    "https://x.test/api/v2/device/uploads/copy",
    "https://x.test/api/v2/device/browse/buckets/test?folder=folder&cursor=cursor&limit=40",
  ]);
});

test("identifies previewable formats and leaves unsupported files as details only", () => {
  expect(previewKind("application/octet-stream", "IMAGE.PNG")).toBe("image");
  expect(previewKind("text/plain", "notes")).toBe("text");
  expect(previewKind("application/pdf", "doc")).toBe("pdf");
  expect(previewKind("audio/mpeg", "song")).toBe("audio");
  expect(previewKind("video/mp4", "movie")).toBe("video");
  expect(previewKind("application/octet-stream", "data.bin")).toBe("other");
});

test("approved prefixes respect path boundaries", () => {
  const bucket = { id: "test", name: "demo", prefixes: ["Photos"] };
  expect(writableAt(bucket, "Photos/2026")).toBe(true);
  expect(writableAt(bucket, "Photos2")).toBe(false);
  expect(writableAt({ ...bucket, prefixes: [] }, "")).toBe(false);
  expect(writableAt({ ...bucket, prefixes: null }, "")).toBe(true);
  expect(relativePath("", "Camera", "a.jpg")).toBe("Camera/a.jpg");
  for (const path of ["/root", "a//b", "../foo", "dir/.", "a\\b"]) expect(validFolder(path)).toBe(false);
});

test("persists the ID before streaming, then renews an expired URL once", async () => {
  const { api, client, callbacks } = setup();
  callbacks.put.mockResolvedValueOnce(403);
  await uploadCopy(client, job, callbacks);
  expect(callbacks.checkpoint).toHaveBeenCalledWith("up");
  expect(callbacks.checkpoint.mock.invocationCallOrder[0]).toBeLessThan(callbacks.put.mock.invocationCallOrder[0]);
  expect(callbacks.put.mock.calls).toEqual([["put", 0, 13, 0], ["fresh", 0, 13, 0]]);
  expect(api.complete).toHaveBeenCalledWith("up");
});

test("resumes only missing or incomplete parts, including a short final part", async () => {
  const { api, client, callbacks } = setup();
  api.status.mockResolvedValue({ ...single, mode: "multipart", partSize: 5, partCount: 3,
    uploaded: [{ number: 1, size: 5 }, { number: 2, size: 2 }] });
  api.sign.mockImplementation(async (_, [number]) => ({ parts: [{ number, url: "part" + number }] }));
  await uploadCopy(client, { ...job, uploadId: "up" }, callbacks);
  expect(api.startCopy).not.toHaveBeenCalled();
  expect(callbacks.put.mock.calls).toEqual([["part2", 5, 5, 5], ["part3", 10, 3, 10]]);
  expect(callbacks.progress).toHaveBeenLastCalledWith(13);
});

test("restarts an expired session and uploads zero bytes", async () => {
  const { api, client, callbacks } = setup();
  const empty = { ...source, size: 0 };
  callbacks.stat.mockResolvedValue(empty);
  api.status.mockRejectedValue(new ApiError(404, "Upload not found"));
  api.startCopy.mockResolvedValue({ ...single, size: 0 });
  await uploadCopy(client, { ...job, source: empty, uploadId: "expired" }, callbacks);
  expect(callbacks.put).toHaveBeenCalledWith("put", 0, 0, 0);
  expect(api.complete).toHaveBeenCalled();
});

test("rejects replacements, changed files and revoked sessions before PUT", async () => {
  const { api, client, callbacks } = setup();
  api.startCopy.mockResolvedValue({ ...single, replace: true });
  await expect(uploadCopy(client, job, callbacks)).rejects.toThrow("new copy");
  callbacks.stat.mockResolvedValueOnce({ ...source, modified: 456 });
  await expect(uploadCopy(client, job, callbacks)).rejects.toThrow("changed");
  api.status.mockRejectedValue(new ApiError(401, "revoked"));
  await expect(uploadCopy(client, { ...job, uploadId: "up" }, callbacks)).rejects.toThrow("revoked");
  expect(callbacks.put).not.toHaveBeenCalled();
  expect(api.complete).not.toHaveBeenCalled();
});

test("backups replace the earlier upload through the normal route", async () => {
  const { api, client, callbacks } = setup();
  await uploadCopy(client, { ...job, replace: true }, callbacks);
  expect(api.startUpload).toHaveBeenCalledWith("test", "Photos/demo.txt", 13, "text/plain");
  expect(api.startCopy).not.toHaveBeenCalled();
  expect(api.complete).toHaveBeenCalled();
});
