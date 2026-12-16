import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { act, render, screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { putWithProgress } from "@/features/uploads/xhr";
import { PublicSharePage, PublicUploadPage, uploadPublicFile } from "./pages";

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
  expect(progress).toHaveBeenLastCalledWith(4);
});

it("aborts a public upload when the signed transfer fails", async () => {
  const fetcher = vi.fn(async (_input: RequestInfo | URL) => json({ upload: { id: "u", mode: "single", url: "https://s3/file" } }));
  vi.stubGlobal("fetch", fetcher);
  vi.mocked(putWithProgress).mockRejectedValueOnce(new Error("S3 unavailable"));
  await expect(uploadPublicFile("token", new File(["x"], "x.txt"), vi.fn())).rejects.toThrow("S3 unavailable");
  expect(fetcher).toHaveBeenLastCalledWith("/api/v2/public/upload-links/token/uploads/u", expect.objectContaining({ method: "DELETE" }));
});

it("reports cumulative bytes across multipart parts", async () => {
  vi.stubGlobal("fetch", vi.fn(async (input: RequestInfo | URL) => {
    const path = String(input);
    if (path.endsWith("/uploads")) return json({ upload: { id: "u", mode: "multipart", partSize: 5, partCount: 2, parts: [{ number: 1, url: "https://s3/1" }, { number: 2, url: "https://s3/2" }] } });
    return json({ file: {} });
  }));
  vi.mocked(putWithProgress).mockImplementation(async (url, _body, opts) => {
    if (url.endsWith("/2")) opts?.onProgress?.(3);
  });
  const progress = vi.fn();
  await uploadPublicFile("token", new File(["abcdefgh"], "f.txt"), progress);
  expect(progress).toHaveBeenCalledWith(5 + 3);
  expect(Math.max(...progress.mock.calls.map(([n]) => n as number))).toBeLessThanOrEqual(8);
});

describe("PublicUploadPage", () => {
  type Pending = { size: number; onProgress?: (n: number) => void; resolve: () => void; reject: (e: Error) => void };
  let puts: Pending[];
  beforeEach(() => {
    vi.useFakeTimers({ toFake: ["Date"] });
    puts = [];
    vi.stubGlobal("fetch", vi.fn(async (input: RequestInfo | URL) => {
      const path = String(input);
      if (path.endsWith("/uploads")) return json({ upload: { id: "u", mode: "single", url: "https://s3/f" } });
      if (path.endsWith("/upload-links/token")) return json({ uploadLink: { folder: "Docs", owner: "Ada", maxFileSize: 0, filesLeft: null, allowedTypes: [] } });
      return json({});
    }));
    vi.mocked(putWithProgress).mockImplementation((_url, body, opts) => new Promise<void>((resolve, reject) => {
      puts.push({ size: body.size, onProgress: opts?.onProgress, resolve, reject });
    }));
  });
  afterEach(() => { vi.useRealTimers(); });

  async function open() {
    const client = new QueryClient({ defaultOptions: { queries: { retry: false } } });
    render(<QueryClientProvider client={client}><PublicUploadPage token="token" /></QueryClientProvider>);
    const input = await screen.findByLabelText("Choose files");
    const user = userEvent.setup({ advanceTimers: (ms) => vi.setSystemTime(Date.now() + ms) });
    await user.upload(input, [new File(["a".repeat(100)], "one.txt"), new File(["b".repeat(200)], "two.txt")]);
    return user;
  }
  const row = (name: string) => screen.getByTitle(name).closest("li") as HTMLElement;

  it("shows one row per file with progress and a summary", async () => {
    await open();
    await waitFor(() => expect(puts).toHaveLength(1));
    expect(screen.getAllByRole("listitem")).toHaveLength(2);
    expect(within(row("two.txt")).getByText("Waiting")).toBeInTheDocument();
    expect(screen.getByText(/Uploading 1 of 2 files/)).toBeInTheDocument();
    await act(async () => { vi.setSystemTime(Date.now() + 1000); puts[0].onProgress?.(50); });
    expect(within(row("one.txt")).getByText(/^50%/)).toBeInTheDocument();
    expect(within(row("one.txt")).getByRole("progressbar")).toHaveAttribute("aria-valuenow", "50");
    await act(async () => { puts[0].resolve(); });
    expect(within(row("one.txt")).getByText("Uploaded")).toBeInTheDocument();
    await waitFor(() => expect(puts).toHaveLength(2));
    expect(screen.getByText(/Uploading 2 of 2 files/)).toBeInTheDocument();
    await act(async () => { puts[1].resolve(); });
    expect(await screen.findByText("2 files uploaded")).toBeInTheDocument();
  });

  it("marks a failed file and summarises", async () => {
    await open();
    await waitFor(() => expect(puts).toHaveLength(1));
    await act(async () => { puts[0].reject(new Error("S3 unavailable")); });
    expect(await screen.findByText("Couldn't upload: S3 unavailable")).toBeInTheDocument();
    await waitFor(() => expect(puts).toHaveLength(2));
    await act(async () => { puts[1].resolve(); });
    expect(await screen.findByText("1 of 2 files uploaded")).toBeInTheDocument();
  });
});
