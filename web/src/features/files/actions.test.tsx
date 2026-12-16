import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { RouterProvider, createMemoryHistory } from "@tanstack/react-router";
import { fireEvent, render, screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { toast } from "sonner";

import type { Bucket, Permission } from "@/api/buckets";
import type { FileItem, FolderItem, Listing } from "@/api/files";
import { createAppRouter } from "@/routes";
import { FolderPicker } from "./folder-picker";
import { reportDeleteFailures } from "./delete";

vi.mock("sonner", () => ({
  toast: Object.assign(vi.fn(), { success: vi.fn(), error: vi.fn(), warning: vi.fn() }),
  Toaster: () => null,
}));

const json = (status: number, body: unknown) =>
  new Response(JSON.stringify(body), { status, headers: { "Content-Type": "application/json" } });

const alice = { id: "u1", email: "alice@example.com", name: "Alice Doe", isAdmin: true };

function bucket(permission: Permission): Bucket {
  return {
    id: "b1",
    name: "photos",
    bucket: "photos",
    endpoint: "acct.r2.cloudflarestorage.com",
    region: "auto",
    accessKeyHint: "AKIA…1234",
    access: { role: "owner", permission },
    team: null,
    createdAt: "2026-01-01T00:00:00Z",
    updatedAt: "2026-01-01T00:00:00Z",
  };
}

function file(id: string, name: string, over: Partial<FileItem> = {}): FileItem {
  return {
    id,
    bucketId: "b1",
    folderId: null,
    name,
    type: "application/octet-stream",
    size: 10,
    key: name,
    uploadedById: "u1",
    uploadedBy: "Alice Doe",
    share: null,
    createdAt: "2026-01-01T00:00:00Z",
    updatedAt: "2026-01-01T00:00:00Z",
    ...over,
  };
}

function folder(id: string, name: string, parentId: string | null = null): FolderItem {
  return {
    id,
    bucketId: "b1",
    parentId,
    name,
    size: 0,
    items: 0,
    createdById: "u1",
    share: null,
    createdAt: "2026-01-01T00:00:00Z",
    updatedAt: "2026-01-01T00:00:00Z",
  };
}

type Call = { method: string; path: string; body?: unknown };
type Opts = {
  permission?: Permission;
  /** Listings by folder id ("" is the root). `path` and `folder` are for the folder itself. */
  listings: Record<string, Partial<Listing>>;
  respond?: (call: Call) => Response | undefined;
};

function mockApi(o: Opts) {
  const calls: Call[] = [];
  const state = structuredClone(o.listings);
  vi.stubGlobal(
    "fetch",
    vi.fn(async (input: RequestInfo | URL, init?: RequestInit) => {
      const url = new URL(String(input), "http://localhost");
      const path = url.pathname.replace("/api/v2", "");
      const method = init?.method ?? "GET";
      const body = typeof init?.body === "string" ? JSON.parse(init.body) : undefined;
      const call = { method, path: path + url.search, body };
      calls.push(call);
      const custom = o.respond?.(call);
      if (custom) return custom;
      if (path === "/auth/setup") return json(200, { needsSetup: false, signupsAllowed: true, passwordReset: false });
      if (path === "/auth/me") return json(200, { user: alice });
      if (path === "/buckets") return json(200, { buckets: [bucket(o.permission ?? "FULL_ACCESS")] });
      if (path === "/stats") return json(200, { stats: { bytes: 1, files: 1, perBucket: [] } });
      const rename = /^\/files\/(\w+)$/.exec(path);
      if (rename && method === "PATCH") {
        for (const l of Object.values(state)) for (const f of l.files ?? []) if (f.id === rename[1] && body.name) f.name = body.name;
        return json(200, { file: { id: rename[1] } });
      }
      if (/^\/(files|folders)\/\w+$/.test(path) && method === "PATCH") return json(200, { file: {}, folder: {} });
      if (/^\/(files|folders)\/\w+$/.test(path) && method === "DELETE") {
        return json(200, { trashed: true, deletedFiles: 0, deletedFolders: 0, failed: [] });
      }
      if (/\/restore$/.test(path)) return json(200, {});
      if (path === "/buckets/b1/items") {
        const key = url.searchParams.get("folderId") ?? "";
        const l = state[key] ?? {};
        const listing: Listing = {
          bucket: { id: "b1", name: "photos", access: bucket(o.permission ?? "FULL_ACCESS").access },
          folder: null,
          path: [],
          folders: [],
          files: [],
          next: "",
          ...l,
        };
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
}

afterEach(() => {
  vi.unstubAllGlobals();
  vi.restoreAllMocks();
  vi.clearAllMocks();
});

async function openMenu(user: ReturnType<typeof userEvent.setup>, name: string) {
  await user.click(await screen.findByRole("button", { name: `Actions for ${name}` }));
}

const writes = (calls: Call[]) => calls.filter((c) => c.method !== "GET");

it("opens row actions at the pointer and leaves links' context menus alone", async () => {
  mockApi({ listings: { "": { files: [file("f1", "a.txt")] } } });
  setup("/b/b1");
  const link = await screen.findByRole("link", { name: "a.txt" });
  expect(fireEvent.contextMenu(link, { clientX: 50, clientY: 100 })).toBe(true);
  const row = link.closest("tr")!;
  expect(fireEvent.contextMenu(row, { clientX: 50, clientY: 100 })).toBe(false);
  expect(await screen.findByRole("menuitem", { name: "Rename" })).toBeInTheDocument();
  expect(row.querySelector('[aria-label="Actions for a.txt"]')).toHaveStyle({ left: "50px", top: "100px" });
});

describe("rename", () => {
  it("PATCHes {name} and the row shows the new name", async () => {
    const calls = mockApi({ listings: { "": { files: [file("f1", "old.txt")] } } });
    const user = userEvent.setup();
    setup("/b/b1");
    await openMenu(user, "old.txt");
    await user.click(await screen.findByRole("menuitem", { name: "Rename" }));
    const input = await screen.findByLabelText("Name");
    expect(input).toHaveValue("old.txt");
    await user.clear(input);
    await user.type(input, "new.txt{Enter}");
    expect(await screen.findByText("new.txt")).toBeInTheDocument();
    expect(writes(calls).find((c) => c.method === "PATCH")).toMatchObject({ path: "/files/f1", body: { name: "new.txt" } });
    expect(screen.queryByText("old.txt")).not.toBeInTheDocument();
  });

  it("selects the name up to the extension", async () => {
    mockApi({ listings: { "": { files: [file("f1", "report.final.pdf")] } } });
    const user = userEvent.setup();
    setup("/b/b1");
    await openMenu(user, "report.final.pdf");
    await user.click(await screen.findByRole("menuitem", { name: "Rename" }));
    const input = (await screen.findByLabelText("Name")) as HTMLInputElement;
    await waitFor(() => expect([input.selectionStart, input.selectionEnd]).toEqual([0, "report.final".length]));
  });

  it("shows a 409 name_taken inline", async () => {
    mockApi({
      listings: { "": { files: [file("f1", "a.txt")] } },
      respond: (c) => (c.method === "PATCH" ? json(409, { error: "taken", code: "name_taken" }) : undefined),
    });
    const user = userEvent.setup();
    setup("/b/b1");
    await openMenu(user, "a.txt");
    await user.click(await screen.findByRole("menuitem", { name: "Rename" }));
    const input = await screen.findByLabelText("Name");
    await user.clear(input);
    await user.type(input, "b.txt{Enter}");
    expect(await screen.findByRole("alert")).toHaveTextContent("There's already a file named b.txt here.");
  });
});

describe("move", () => {
  const nested = {
    "": { folders: [folder("d1", "Trips")] },
    d1: {
      folder: folder("d1", "Trips"),
      path: [{ id: "d1", name: "Trips" }],
      folders: [folder("d2", "Sub", "d1")],
      files: [file("f1", "a.txt", { folderId: "d1" })],
    },
  };

  it("sends folderId null for a file moved to the root", async () => {
    const calls = mockApi({ listings: nested });
    const user = userEvent.setup();
    setup("/b/b1?folder=d1");
    await openMenu(user, "a.txt");
    await user.click(await screen.findByRole("menuitem", { name: "Move to…" }));
    const dialog = await screen.findByRole("dialog");
    await user.click(await within(dialog).findByRole("button", { name: "photos" }));
    await user.click(await within(dialog).findByRole("button", { name: "Move here" }));
    await waitFor(() => expect(writes(calls).find((c) => c.method === "PATCH")).toBeTruthy());
    expect(writes(calls).find((c) => c.method === "PATCH")).toMatchObject({ path: "/files/f1", body: { folderId: null } });
  });

  it("sends parentId null for a folder moved to the root", async () => {
    const calls = mockApi({ listings: nested });
    const user = userEvent.setup();
    setup("/b/b1?folder=d1");
    await openMenu(user, "Sub");
    await user.click(await screen.findByRole("menuitem", { name: "Move to…" }));
    const dialog = await screen.findByRole("dialog");
    await user.click(await within(dialog).findByRole("button", { name: "photos" }));
    await user.click(await within(dialog).findByRole("button", { name: "Move here" }));
    await waitFor(() => expect(writes(calls).find((c) => c.method === "PATCH")).toBeTruthy());
    expect(writes(calls).find((c) => c.method === "PATCH")).toMatchObject({ path: "/folders/d2", body: { parentId: null } });
  });

  it("shows a 409 as a toast and keeps the dialog open", async () => {
    mockApi({ listings: nested, respond: (c) => (c.method === "PATCH" ? json(409, { error: "x", code: "name_taken" }) : undefined) });
    const user = userEvent.setup();
    setup("/b/b1?folder=d1");
    await openMenu(user, "a.txt");
    await user.click(await screen.findByRole("menuitem", { name: "Move to…" }));
    const dialog = await screen.findByRole("dialog");
    await user.click(await within(dialog).findByRole("button", { name: "photos" }));
    await user.click(await within(dialog).findByRole("button", { name: "Move here" }));
    await waitFor(() => expect(toast.error).toHaveBeenCalledWith("There's already a file named a.txt here."));
    expect(screen.getByRole("dialog")).toBeInTheDocument();
  });

  it("disables the moved folder in the picker", async () => {
    mockApi({ listings: nested });
    const user = userEvent.setup();
    setup("/b/b1?folder=d1");
    await openMenu(user, "Sub");
    await user.click(await screen.findByRole("menuitem", { name: "Move to…" }));
    const dialog = await screen.findByRole("dialog");
    expect(await within(dialog).findByRole("button", { name: "Sub" })).toBeDisabled();
  });

  it("can't pick a folder inside a moved folder", async () => {
    mockApi({
      listings: {
        d3: {
          folder: folder("d3", "Deep", "d2"),
          path: [
            { id: "d2", name: "Sub" },
            { id: "d3", name: "Deep" },
          ],
        },
      },
    });
    const queryClient = new QueryClient({ defaultOptions: { queries: { retry: false } } });
    render(
      <QueryClientProvider client={queryClient}>
        <FolderPicker bucketId="b1" initialFolderId="d3" excludeIds={["d2"]} onPick={() => {}} />
      </QueryClientProvider>,
    );
    expect(await screen.findByRole("button", { name: "Deep" })).toBeInTheDocument();
    expect(screen.getByRole("button", { name: "Move here" })).toBeDisabled();
  });
});

describe("trash", () => {
  const two = { "": { files: [file("f1", "a.txt"), file("f2", "b.txt")] } };

  it("deletes two selected files one by one, shows one toast and Undo restores both", async () => {
    const calls = mockApi({ listings: two });
    const user = userEvent.setup();
    setup("/b/b1");
    await user.click(await screen.findByRole("checkbox", { name: "Select a.txt" }));
    await user.click(screen.getByRole("checkbox", { name: "Select b.txt" }));
    expect(screen.getByText("2 selected")).toBeInTheDocument();
    await user.click(screen.getByRole("button", { name: "Move to trash" }));
    await waitFor(() => expect(toast.success).toHaveBeenCalledTimes(1));
    expect(writes(calls).filter((c) => c.method === "DELETE").map((c) => c.path)).toEqual(["/files/f1", "/files/f2"]);
    const [message, opts] = vi.mocked(toast.success).mock.calls[0] as [string, { action: { label: string; onClick: () => void } }];
    expect(message).toBe("Moved 2 items to trash");
    expect(opts.action.label).toBe("Undo");
    opts.action.onClick();
    await waitFor(() => expect(calls.filter((c) => c.path.endsWith("/restore"))).toHaveLength(2));
    expect(calls.filter((c) => c.path.endsWith("/restore")).map((c) => c.path)).toEqual([
      "/trash/files/f1/restore",
      "/trash/files/f2/restore",
    ]);
  });

  it("warns with the first failed path when a folder delete returns 207", async () => {
    mockApi({
      listings: { "": { folders: [folder("d1", "Trips")] } },
      respond: (c) =>
        c.method === "DELETE"
          ? json(207, {
              trashed: true,
              deletedFiles: 0,
              deletedFolders: 0,
              failed: [{ id: "x", path: "a/b.jpg", error: "boom" }, { id: "y", path: "a/c.jpg", error: "boom" }],
            })
          : undefined,
    });
    const user = userEvent.setup();
    setup("/b/b1");
    await openMenu(user, "Trips");
    await user.click(await screen.findByRole("menuitem", { name: "Move to trash" }));
    await waitFor(() => expect(toast.warning).toHaveBeenCalledWith("2 items couldn't be deleted: a/b.jpg and 1 more"));
    expect(toast.success).toHaveBeenCalledWith("Moved 1 item to trash", expect.anything());
  });

  it("reportDeleteFailures names a single path", () => {
    reportDeleteFailures(207, {
      trashed: true,
      deletedFiles: 0,
      deletedFolders: 0,
      failed: [{ id: "x", path: "a/b.jpg", error: "" }],
    });
    expect(toast.warning).toHaveBeenCalledWith("1 item couldn't be deleted: a/b.jpg");
  });
});

describe("permissions", () => {
  it("READ_WRITE sees Move to trash only on its own files and never on folders", async () => {
    mockApi({
      permission: "READ_WRITE",
      listings: {
        "": {
          folders: [folder("d1", "Trips")],
          files: [file("f1", "mine.txt"), file("f2", "theirs.txt", { uploadedById: "u2" })],
        },
      },
    });
    const user = userEvent.setup();
    setup("/b/b1");
    await openMenu(user, "mine.txt");
    expect(await screen.findByRole("menuitem", { name: "Move to trash" })).toBeInTheDocument();
    expect(screen.getByRole("menuitem", { name: "Rename" })).toBeInTheDocument();
    await user.keyboard("{Escape}");
    await openMenu(user, "theirs.txt");
    expect(await screen.findByRole("menuitem", { name: "Rename" })).toBeInTheDocument();
    expect(screen.queryByRole("menuitem", { name: "Move to trash" })).not.toBeInTheDocument();
    await user.keyboard("{Escape}");
    await openMenu(user, "Trips");
    expect(await screen.findByRole("menuitem", { name: "Rename" })).toBeInTheDocument();
    expect(screen.queryByRole("menuitem", { name: "Move to trash" })).not.toBeInTheDocument();
  });

  it("READ_ONLY only gets Download", async () => {
    mockApi({ permission: "READ_ONLY", listings: { "": { files: [file("f1", "a.txt")] } } });
    const user = userEvent.setup();
    setup("/b/b1");
    await openMenu(user, "a.txt");
    expect(await screen.findByRole("menuitem", { name: "Download" })).toBeInTheDocument();
    expect(screen.queryByRole("menuitem", { name: "Rename" })).not.toBeInTheDocument();
    expect(screen.queryByRole("menuitem", { name: "Move to…" })).not.toBeInTheDocument();
  });
});

describe("download", () => {
  function captureAnchors() {
    const hrefs: string[] = [];
    vi.spyOn(HTMLAnchorElement.prototype, "click").mockImplementation(function (this: HTMLAnchorElement) {
      hrefs.push(this.getAttribute("href") ?? "");
    });
    return hrefs;
  }

  it("downloads a file through the redirect URL", async () => {
    mockApi({ listings: { "": { files: [file("f1", "a.txt")] } } });
    const hrefs = captureAnchors();
    const user = userEvent.setup();
    setup("/b/b1");
    await openMenu(user, "a.txt");
    await user.click(await screen.findByRole("menuitem", { name: "Download" }));
    expect(hrefs).toEqual(["/api/v2/files/f1/download?redirect=1"]);
  });

  it("downloads a folder as a zip by navigation", async () => {
    mockApi({ listings: { "": { folders: [folder("d1", "Trips")] } } });
    const hrefs = captureAnchors();
    const user = userEvent.setup();
    setup("/b/b1");
    await openMenu(user, "Trips");
    await user.click(await screen.findByRole("menuitem", { name: "Download as zip" }));
    expect(hrefs).toEqual(["/api/v2/folders/d1/zip"]);
  });

  it("offers Download in the selection bar only for exactly one item", async () => {
    mockApi({ listings: { "": { files: [file("f1", "a.txt"), file("f2", "b.txt")] } } });
    const user = userEvent.setup();
    setup("/b/b1");
    await user.click(await screen.findByRole("checkbox", { name: "Select a.txt" }));
    const bar = screen.getByRole("toolbar");
    expect(within(bar).getByRole("button", { name: "Download" })).toBeInTheDocument();
    await user.click(screen.getByRole("checkbox", { name: "Select b.txt" }));
    expect(within(bar).queryByRole("button", { name: "Download" })).not.toBeInTheDocument();
    await user.click(within(bar).getByRole("button", { name: "Clear" }));
    expect(screen.queryByRole("toolbar")).not.toBeInTheDocument();
  });
});
