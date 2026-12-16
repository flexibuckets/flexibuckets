import { describe, expect, it, vi } from "vitest";
import { queryClient } from "@/lib/query-client";

vi.mock("@/api/uploads", () => ({
  startUpload: vi.fn(async (bucketId: string, input: { name: string; size: number; folderId?: string | null }) => ({
    id: "up1",
    fileId: "file-1",
    bucketId,
    folderId: input.folderId ?? null,
    name: input.name,
    key: "k",
    size: input.size,
    type: "text/plain",
    replace: false,
    mode: "single",
    url: "https://s3/single",
    urlExpiresAt: "",
    expiresAt: "",
  })),
  signParts: vi.fn(),
  getUpload: vi.fn(),
  completeUpload: vi.fn(async () => ({ id: "file-1" })),
  abortUpload: vi.fn(async () => {}),
}));

vi.mock("./xhr", async (orig) => ({
  ...(await orig<typeof import("./xhr")>()),
  putWithProgress: vi.fn(async () => {}),
}));

describe("upload store", () => {
  it("refreshes the folder listing and stats when an upload finishes, with no component mounted", async () => {
    const invalidate = vi.spyOn(queryClient, "invalidateQueries").mockResolvedValue();
    const { uploadEngine } = await import("./store");
    const file = { name: "a.txt", size: 3, type: "text/plain", lastModified: 1 } as File;
    uploadEngine.add([{ file, bucketId: "b1", folderId: "f1" }]);
    await vi.waitFor(() => expect(uploadEngine.getSnapshot()[0].status).toBe("done"));

    expect(invalidate).toHaveBeenCalledWith({ queryKey: ["items", "b1", "f1"] });
    expect(invalidate).toHaveBeenCalledWith({ queryKey: ["stats"] });
    expect(invalidate).toHaveBeenCalledTimes(2);

    // Later snapshot changes do not refresh the same job again.
    uploadEngine.add([]);
    expect(invalidate).toHaveBeenCalledTimes(2);
  });
});
