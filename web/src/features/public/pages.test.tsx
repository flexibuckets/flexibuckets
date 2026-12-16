import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { render, screen } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { putWithProgress } from "@/features/uploads/xhr";
import { PublicSharePage, uploadPublicFile } from "./pages";

vi.mock("@/features/uploads/xhr", () => ({ putWithProgress: vi.fn() }));
const json = (body: unknown, status = 200) => new Response(JSON.stringify(body), {
  status, headers: { "Content-Type": "application/json" },
});

afterEach(() => { vi.clearAllMocks(); vi.unstubAllGlobals(); });

it("browses a shared folder and downloads through signed endpoints", async () => {
  const fetcher = vi.fn(async (input: RequestInfo | URL) => {
    const path = String(input);
    if (path.endsWith("/shares/token")) return json({ share: { kind: "folder", name: "Photos", sharedBy: "Ada" } });
    if (path.includes("folderId=child")) return json({ path: [{ id: "child", name: "Day" }], folders: [], files: [{ id: "file", name: "photo.jpg", size: 42 }], next: "" });
    return json({ path: [{ id: "root", name: "Photos" }], folders: [{ id: "child", name: "Day" }], files: [], next: "" });
  });
  vi.stubGlobal("fetch", fetcher);
  const client = new QueryClient({ defaultOptions: { queries: { retry: false } } });
  render(<QueryClientProvider client={client}><PublicSharePage token="token" /></QueryClientProvider>);
  expect(await screen.findByRole("heading", { name: "Photos" })).toBeInTheDocument();
  await userEvent.click(await screen.findByRole("button", { name: "Day/" }));
  expect(await screen.findByText("photo.jpg")).toBeInTheDocument();
  expect(screen.getByRole("link", { name: "Download" })).toHaveAttribute("href", "/api/v2/public/shares/token/download?redirect=1&fileId=file");
  expect(screen.getByRole("link", { name: "Download as zip" })).toHaveAttribute("href", "/api/v2/public/shares/token/zip?folderId=child");
});

it("uploads public multipart data directly to signed URLs and completes", async () => {
  const fetcher = vi.fn(async (input: RequestInfo | URL) => {
    const path = String(input);
    if (path.endsWith("/uploads")) return json({ upload: { id: "u", mode: "multipart", partSize: 2, partCount: 2, parts: [{ number: 1, url: "https://s3/1" }] } });
    if (path.endsWith("/sign")) return json({ upload: { parts: [{ number: 2, url: "https://s3/2" }] } });
    return json({ file: {} });
  });
  vi.stubGlobal("fetch", fetcher);
  const progress = vi.fn();
  await uploadPublicFile("token", new File(["abcd"], "file.txt"), progress);
  expect(vi.mocked(putWithProgress).mock.calls.map(([url, body]) => [url, body.size])).toEqual([["https://s3/1", 2], ["https://s3/2", 2]]);
  expect(fetcher.mock.calls.map(([path]) => path)).toEqual([
    "/api/v2/public/upload-links/token/uploads",
    "/api/v2/public/upload-links/token/uploads/u/sign",
    "/api/v2/public/upload-links/token/uploads/u/complete",
  ]);
  expect(progress).toHaveBeenLastCalledWith(100);
});

it("aborts a public upload when the signed transfer fails", async () => {
  const fetcher = vi.fn(async (_input: RequestInfo | URL) => json({ upload: { id: "u", mode: "single", url: "https://s3/file" } }));
  vi.stubGlobal("fetch", fetcher);
  vi.mocked(putWithProgress).mockRejectedValueOnce(new Error("S3 unavailable"));
  await expect(uploadPublicFile("token", new File(["x"], "x.txt"), vi.fn())).rejects.toThrow("S3 unavailable");
  expect(fetcher).toHaveBeenLastCalledWith("/api/v2/public/upload-links/token/uploads/u", expect.objectContaining({ method: "DELETE" }));
});
