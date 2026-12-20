import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { RouterProvider, createMemoryHistory } from "@tanstack/react-router";
import { render, screen, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";

import type { Bucket, Permission } from "@/api/buckets";
import type { FileItem, FolderItem, Listing } from "@/api/files";
import { createAppRouter } from "@/routes";
import { fileKind } from "./file-icon";

vi.mock("sonner", () => ({ toast: { success: vi.fn(), error: vi.fn() }, Toaster: () => null }));

const json = (status: number, body: unknown) =>
  new Response(JSON.stringify(body), { status, headers: { "Content-Type": "application/json" } });

const alice = { id: "u1", email: "alice@example.com", name: "Alice Doe", isAdmin: true };

function bucket(permission: Permission = "FULL_ACCESS"): Bucket {
  return {
    id: "b1",
    name: "photos",
    bucket: "photos",
    endpoint: "acct.r2.cloudflarestorage.com",
    region: "auto",
    provider: "CLOUDFLARE",
    accessKeyHint: "AKIA…1234",
    access: { role: "owner", permission },
    team: null,
    createdAt: "2026-01-01T00:00:00Z",
    updatedAt: "2026-01-01T00:00:00Z",
  };
}

function file(id: string, name: string, size: number, over: Partial<FileItem> = {}): FileItem {
  return {
    id,
    bucketId: "b1",
    folderId: null,
    name,
    type: "application/octet-stream",
    size,
    key: name,
    uploadedById: "u1",
    uploadedBy: "Alice Doe",
    share: null,
    createdAt: "2026-01-01T00:00:00Z",
    updatedAt: "2026-01-01T00:00:00Z",
    ...over,
  };
}

function folder(id: string, name: string, items: number, parentId: string | null = null): FolderItem {
  return {
    id,
    bucketId: "b1",
    parentId,
    name,
    size: 0,
    items,
    createdById: "u1",
    share: null,
    createdAt: "2026-01-01T00:00:00Z",
    updatedAt: "2026-01-01T00:00:00Z",
  };
}

type Call = { method: string; path: string; body?: unknown };
type Opts = {
  permission?: Permission;
  /** Listings by folder id ("" is the root); each entry is one page. */
  listings?: Record<string, Partial<Listing>[]>;
  missing?: string[];
};

function mockApi(o: Opts = {}) {
  const calls: Call[] = [];
  const extraFolders: FolderItem[] = [];
  vi.stubGlobal(
    "fetch",
    vi.fn(async (input: RequestInfo | URL, init?: RequestInit) => {
      const url = new URL(String(input), "http://localhost");
      const path = url.pathname.replace("/api/v2", "");
      const method = init?.method ?? "GET";
      const body = typeof init?.body === "string" ? JSON.parse(init.body) : undefined;
      calls.push({ method, path: path + url.search, body });
      if (path === "/auth/setup") return json(200, { needsSetup: false, signupsAllowed: true, passwordReset: false });
      if (path === "/auth/me") return json(200, { user: alice });
      if (path === "/buckets") return json(200, { buckets: [bucket(o.permission)] });
      if (path === "/stats") return json(200, { stats: { bytes: 1, files: 1, perBucket: [] } });
      if (path === "/buckets/b1/folders" && method === "POST") {
        const made = folder("new1", body.name, 0, body.parentId);
        extraFolders.push(made);
        return json(201, { folder: made });
      }
      if (path === "/buckets/b1/items") {
        const folderId = url.searchParams.get("folderId") ?? "";
        if (o.missing?.includes(folderId)) return json(404, { error: "Folder not found" });
        const pages = o.listings?.[folderId] ?? [{}];
        const cursor = url.searchParams.get("cursor");
        const index = cursor ? Number(cursor) : 0;
        const page = pages[index];
        const first = pages[0];
        const listing: Listing = {
          bucket: { id: "b1", name: "photos", access: bucket(o.permission).access },
          folder: null,
          path: [],
          folders: index === 0 ? [...(first.folders ?? []), ...(folderId === "" ? extraFolders : [])] : [],
          files: [],
          next: index + 1 < pages.length ? String(index + 1) : "",
          ...page,
        };
        if (index !== 0) listing.folders = [];
        return json(200, listing);
      }
      return json(404, { error: "nope" });
    }),
  );
  return calls;
}

function setup(path: string) {
  const queryClient = new QueryClient({ defaultOptions: { queries: { retry: false } } });
  const router = createAppRouter(queryClient, createMemoryHistory({ initialEntries: [path] }));
  render(
    <QueryClientProvider client={queryClient}>
      <RouterProvider router={router} />
    </QueryClientProvider>,
  );
  return { router };
}

afterEach(() => {
  vi.unstubAllGlobals();
  vi.clearAllMocks();
});

const threePages = {
  "": [
    { files: [file("f1", "a-small.bin", 10), file("f2", "b.bin", 20)] },
    { files: [file("f3", "c.bin", 30), file("f4", "d.bin", 40)] },
    { files: [file("f5", "e-huge.bin", 5000), file("f6", "file10.bin", 50), file("f7", "file2.bin", 60)] },
  ],
};

function rowNames() {
  return screen
    .getAllByRole("row")
    .slice(1)
    .map((r) => within(r).getByRole("link").textContent);
}

describe("file browser", () => {
  it("renders every file from a 3-page listing, sorted by name", async () => {
    mockApi({ listings: threePages });
    setup("/b/b1");
    await screen.findByText("e-huge.bin");
    expect(rowNames()).toEqual(["a-small.bin", "b.bin", "c.bin", "d.bin", "e-huge.bin", "file2.bin", "file10.bin"]);
    expect(screen.getByRole("heading", { level: 1, name: "photos" })).toBeInTheDocument();
  });

  it("puts the largest file first with sort=size&dir=desc and ignores invalid values", async () => {
    mockApi({ listings: threePages });
    setup("/b/b1?sort=size&dir=desc");
    await screen.findByText("e-huge.bin");
    expect(rowNames()[0]).toBe("e-huge.bin");
  });

  it("falls back to name ascending for invalid search values", async () => {
    mockApi({ listings: threePages });
    setup("/b/b1?sort=colour&dir=sideways");
    await screen.findByText("e-huge.bin");
    expect(rowNames()[0]).toBe("a-small.bin");
  });

  it("shows item counts on folder cards", async () => {
    mockApi({ listings: { "": [{ folders: [folder("d1", "Receipts", 1), folder("d2", "Photos", 124)] }] } });
    setup("/b/b1");
    expect(await screen.findByText("1 item")).toBeInTheDocument();
    expect(screen.getByText("124 items")).toBeInTheDocument();
    expect(screen.getByRole("link", { name: /Receipts/ })).toHaveAttribute("href", expect.stringContaining("folder=d1"));
  });

  it("titles a folder by its name and links each breadcrumb to ?folder=<id>", async () => {
    const inner = folder("d2", "2026", 0, "d1");
    mockApi({
      listings: {
        d2: [
          {
            folder: inner,
            path: [
              { id: "d1", name: "Trips" },
              { id: "d2", name: "2026" },
            ],
            files: [file("f1", "beach.jpg", 5)],
          },
        ],
      },
    });
    setup("/b/b1?folder=d2");
    await screen.findByText("beach.jpg");
    expect(screen.getByRole("heading", { level: 1, name: "2026" })).toBeInTheDocument();
    const nav = screen.getByRole("navigation", { name: "Breadcrumb" });
    const links = within(nav).getAllByRole("link");
    expect(links.map((l) => l.textContent)).toEqual(["photos", "Trips", "2026"]);
    expect(links[0].getAttribute("href")).not.toContain("folder=");
    expect(links[1]).toHaveAttribute("href", expect.stringContaining("folder=d1"));
    expect(links[2]).toHaveAttribute("href", expect.stringContaining("folder=d2"));
  });

  it("selects a range with shift-click, and everything with the header checkbox", async () => {
    mockApi({ listings: { "": [{ files: ["a", "b", "c", "d", "e"].map((n, i) => file(`f${i}`, `${n}.bin`, i)) }] } });
    const user = userEvent.setup();
    setup("/b/b1");
    await screen.findByText("a.bin");
    await user.click(screen.getByRole("checkbox", { name: "Select b.bin" }));
    await user.keyboard("{Shift>}");
    await user.click(screen.getByRole("checkbox", { name: "Select d.bin" }));
    await user.keyboard("{/Shift}");
    const checked = (n: string) => (screen.getByRole("checkbox", { name: `Select ${n}.bin` }) as HTMLElement).getAttribute("aria-checked");
    expect(["a", "b", "c", "d", "e"].map(checked)).toEqual(["false", "true", "true", "true", "false"]);

    await user.click(screen.getByRole("checkbox", { name: "Select all files" }));
    expect(["a", "b", "c", "d", "e"].map(checked)).toEqual(["true", "true", "true", "true", "true"]);
    await user.click(screen.getByRole("checkbox", { name: "Select all files" }));
    expect(["a", "b", "c", "d", "e"].map(checked)).toEqual(["false", "false", "false", "false", "false"]);
  });

  it("creates a folder with the name and parent, and shows the new card", async () => {
    const calls = mockApi({ listings: { "": [{ files: [file("f1", "a.bin", 1)] }] } });
    const user = userEvent.setup();
    setup("/b/b1");
    await screen.findByText("a.bin");
    await user.click(screen.getByRole("button", { name: "New folder" }));
    await user.type(screen.getByLabelText("Folder name"), "Invoices");
    await user.click(screen.getByRole("button", { name: "Create folder" }));
    expect(await screen.findByRole("link", { name: /Invoices/ })).toBeInTheDocument();
    const post = calls.find((c) => c.method === "POST" && c.path === "/buckets/b1/folders");
    expect(post?.body).toEqual({ name: "Invoices", parentId: null });
  });

  it("creates a folder inside the open folder", async () => {
    const calls = mockApi({ listings: { d1: [{ folder: folder("d1", "Trips", 0), path: [{ id: "d1", name: "Trips" }] }] } });
    const user = userEvent.setup();
    setup("/b/b1?folder=d1");
    await screen.findByText("This folder is empty");
    await user.click(screen.getByRole("button", { name: "New folder" }));
    await user.type(screen.getByLabelText("Folder name"), "Spain");
    await user.click(screen.getByRole("button", { name: "Create folder" }));
    await vi.waitFor(() =>
      expect(calls.find((c) => c.method === "POST")?.body).toEqual({ name: "Spain", parentId: "d1" }),
    );
  });

  it("hides New folder in a read-only bucket", async () => {
    mockApi({ permission: "READ_ONLY", listings: { "": [{ files: [file("f1", "a.bin", 1)] }] } });
    setup("/b/b1");
    await screen.findByText("a.bin");
    expect(screen.queryByRole("button", { name: "New folder" })).not.toBeInTheDocument();
  });

  it("shows the empty folder copy", async () => {
    mockApi();
    setup("/b/b1");
    expect(await screen.findByText("This folder is empty")).toBeInTheDocument();
    expect(screen.getByText("Drop files here or use Upload.")).toBeInTheDocument();
  });

  it("explains a missing folder and links to the bucket root", async () => {
    mockApi({ missing: ["gone"] });
    setup("/b/b1?folder=gone");
    expect(await screen.findByText("This folder doesn't exist anymore")).toBeInTheDocument();
    expect(screen.getByRole("link", { name: "Go to the bucket root" })).toHaveAttribute("href", "/b/b1");
  });

  it("opens a file by setting file in the search, and shows a Shared pill", async () => {
    mockApi({ listings: { "": [{ files: [file("f1", "a.bin", 1, { share: { token: "t", expiresAt: null } })] }] } });
    const user = userEvent.setup();
    const { router } = setup("/b/b1");
    const link = await screen.findByRole("link", { name: /a\.bin/ });
    expect(within(screen.getAllByRole("row")[1]).getByText("Shared")).toBeInTheDocument();
    await user.click(link);
    expect(router.state.location.search).toMatchObject({ file: "f1" });
    expect(await screen.findByRole("dialog")).toBeInTheDocument();
  });

  it("switches to the grid, remembers it, and thumbnails small images only", async () => {
    mockApi({
      listings: {
        "": [
          {
            files: [
              file("i1", "small.png", 1000, { type: "image/png" }),
              file("i2", "huge.png", 30 * 1024 * 1024, { type: "image/png" }),
            ],
          },
        ],
      },
    });
    const user = userEvent.setup();
    setup("/b/b1");
    await screen.findByText("small.png");
    await user.click(screen.getByRole("button", { name: "Grid view" }));
    expect(localStorage.getItem("fb-view")).toBe("grid");
    const imgs = screen.getByRole("main").querySelectorAll("img");
    expect(imgs).toHaveLength(1);
    expect(imgs[0]).toHaveAttribute("src", "/api/v2/files/i1/download?redirect=1&inline=1");
    expect(imgs[0]).toHaveAttribute("loading", "lazy");
  });
});

describe("fileKind", () => {
  it("classifies by type, then by extension", () => {
    expect(fileKind("image/png", "x")).toBe("image");
    expect(fileKind("video/mp4", "x")).toBe("video");
    expect(fileKind("audio/mpeg", "x")).toBe("audio");
    expect(fileKind("application/pdf", "x")).toBe("pdf");
    expect(fileKind("text/plain", "x")).toBe("text");
    expect(fileKind("application/zip", "x")).toBe("archive");
    expect(fileKind("application/octet-stream", "backup.tar")).toBe("archive");
    expect(fileKind("application/octet-stream", "report.PDF")).toBe("pdf");
    expect(fileKind("application/octet-stream", "blob")).toBe("other");
  });
});
