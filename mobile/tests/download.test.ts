const mockDelete = jest.fn();
const mockCreate = jest.fn();
const mockDownload = jest.fn();
let mockExisting: { delete: () => void }[] = [];
const order: string[] = [];

jest.mock("expo-file-system", () => {
  class Directory {
    uri: string;
    exists = true;
    constructor(...parts: (string | { uri: string })[]) {
      this.uri = parts.map((x) => (typeof x === "string" ? x : x.uri)).join("/");
    }
    create(opts?: unknown) {
      mockCreate(this.uri, opts);
    }
    list() {
      return mockExisting;
    }
  }
  class File {
    uri: string;
    constructor(...parts: (string | { uri: string })[]) {
      this.uri = parts.map((p) => (typeof p === "string" ? p : p.uri)).join("/");
    }
    static downloadFileAsync = (...a: unknown[]) => mockDownload(...a);
  }
  return { Directory, File, Paths: { cache: new Directory("file:///cache") } };
});

import { StorageUnreachable, cleanDownloads, downloadFile } from "../src/features/download";

beforeEach(() => {
  jest.clearAllMocks();
  order.length = 0;
  mockExisting = [
    { delete: () => { mockDelete("a"); order.push("clean"); } },
    { delete: () => { mockDelete("b"); order.push("clean"); } },
  ];
});

describe("cleanDownloads", () => {
  it("deletes existing files in the downloads directory", () => {
    cleanDownloads();
    expect(mockDelete).toHaveBeenCalledTimes(2);
  });
});

describe("downloadFile", () => {
  it("cleans first, then writes into cache/downloads/<name>", async () => {
    mockDownload.mockImplementation(async (_u: string, f: { uri: string }) => {
      order.push("download");
      return f;
    });
    const r = await downloadFile("https://s3.example.com/x?sig=1", "report.pdf", () => {});
    expect(order).toEqual(["clean", "clean", "download"]);
    expect(mockDownload.mock.calls[0][0]).toBe("https://s3.example.com/x?sig=1");
    expect(r.uri).toBe("file:///cache/downloads/report.pdf");
  });

  it("reports progress", async () => {
    const onProgress = jest.fn();
    mockDownload.mockImplementation(async (_u: string, f: unknown, o: { onProgress: (d: object) => void }) => {
      o.onProgress({ bytesWritten: 5, totalBytes: 10 });
      return f;
    });
    await downloadFile("https://s3.example.com/x", "a.txt", onProgress);
    expect(onProgress).toHaveBeenCalledWith(5, 10);
  });

  it("turns a network failure into StorageUnreachable", async () => {
    mockDownload.mockRejectedValue(new Error("java.net.ConnectException: failed to connect"));
    await expect(downloadFile("https://s3.example.com/x", "a.txt", () => {})).rejects.toBeInstanceOf(
      StorageUnreachable,
    );
  });
});
