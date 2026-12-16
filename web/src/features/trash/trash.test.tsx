import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { RouterProvider, createMemoryHistory } from "@tanstack/react-router";
import { render, screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { toast } from "sonner";

import type { Permission } from "@/api/buckets";
import type { TrashItem } from "@/api/trash";
import { createAppRouter } from "@/routes";

vi.mock("sonner", () => ({
  toast: Object.assign(vi.fn(), { success: vi.fn(), error: vi.fn(), warning: vi.fn() }),
  Toaster: () => null,
}));

const json = (status: number, body: unknown) =>
  new Response(JSON.stringify(body), { status, headers: { "Content-Type": "application/json" } });
const user = { id: "u1", name: "Ada", email: "ada@example.com", isAdmin: true };
const base = {
  size: 1024,
  files: 1,
  trashedAt: "2026-12-14T12:00:00Z",
  trashedBy: { id: "u1", name: "Ada" },
  purgeAt: "2027-01-13T12:00:00Z",
};
const file: TrashItem = { ...base, kind: "file", id: "f1", name: "beach.jpg", restoreTo: [{ id: "d2", name: "Trips" }, { id: "d3", name: "Goa" }] };
const folder: TrashItem = { ...base, kind: "folder", id: "d1", name: "Holiday", restoreTo: [] };
type Call = { method: string; path: string };

function setup(opts: { items?: TrashItem[]; permission?: Permission; path?: string; emptyResponses?: unknown[]; purgeResponse?: unknown; noBuckets?: boolean } = {}) {
  const permission = opts.permission ?? "FULL_ACCESS";
  const access = { role: "owner", permission };
  const bucket = { id: "b1", name: "photos-r2", access };
  let items = [...(opts.items ?? [])];
  const emptyResponses = [...(opts.emptyResponses ?? [])];
  const calls: Call[] = [];
  vi.stubGlobal("fetch", vi.fn(async (input: RequestInfo | URL, init?: RequestInit) => {
    const url = new URL(String(input), "http://localhost");
    const path = url.pathname.replace("/api/v2", "");
    const method = init?.method ?? "GET";
    calls.push({ method, path });
    if (path === "/auth/setup") return json(200, { needsSetup: false });
    if (path === "/auth/me") return json(200, { user });
    if (path === "/buckets") return json(200, { buckets: opts.noBuckets ? [] : [bucket] });
    if (path === "/stats") return json(200, { stats: { bytes: 0, files: 0, perBucket: [] } });
    if (path === "/buckets/b1/trash" && method === "GET") return json(200, { bucket, items, next: "" });
    if (path === "/buckets/b1/trash" && method === "DELETE") {
      const response = emptyResponses.shift() as { truncated?: boolean; failed?: unknown[] } | undefined;
      if (!response?.truncated) items = [];
      return json(response?.failed?.length ? 207 : 200, { trashed: false, deletedFiles: 1, deletedFolders: 0, failed: [], items: 1, truncated: false, ...response });
    }
    if (/^\/trash\/(files|folders)\/\w+\/restore$/.test(path) && method === "POST") {
      const id = path.split("/")[3];
      items = items.filter((i) => i.id !== id);
      return json(200, { kind: path.includes("/files/") ? "file" : "folder" });
    }
    if (/^\/trash\/(files|folders)\/\w+$/.test(path) && method === "DELETE") {
      if (opts.purgeResponse) return json(207, opts.purgeResponse);
      const id = path.split("/")[3];
      items = items.filter((i) => i.id !== id);
      return json(200, { trashed: false, deletedFiles: 1, deletedFolders: 0, failed: [] });
    }
    return json(404, { error: "Not found" });
  }));
  const client = new QueryClient({ defaultOptions: { queries: { retry: false } } });
  const router = createAppRouter(client, createMemoryHistory({ initialEntries: [opts.path ?? "/b/b1/trash"] }));
  render(<QueryClientProvider client={client}><RouterProvider router={router} /></QueryClientProvider>);
  return { calls, router };
}

afterEach(() => {
  vi.unstubAllGlobals();
  vi.clearAllMocks();
});

describe("trash", () => {
  it("shows restore paths, root and retention", async () => {
    setup({ items: [file, folder] });
    expect(await screen.findByRole("heading", { name: "Trash" })).toBeInTheDocument();
    expect(screen.getByText("photos-r2 · items are deleted for good after 30 days")).toBeInTheDocument();
    expect(screen.getByText("from Trips › Goa")).toBeInTheDocument();
    expect(screen.getByText("from photos-r2")).toBeInTheDocument();
  });

  it("restores a file and refreshes the list", async () => {
    const { calls } = setup({ items: [file] });
    const u = userEvent.setup();
    await u.click(await screen.findByRole("button", { name: "Restore beach.jpg" }));
    await waitFor(() => expect(screen.queryByText("beach.jpg")).not.toBeInTheDocument());
    expect(calls).toContainEqual({ method: "POST", path: "/trash/files/f1/restore" });
    expect(toast.success).toHaveBeenCalledWith("Restored beach.jpg");
  });

  it("confirms before permanently deleting a folder", async () => {
    const { calls } = setup({ items: [folder] });
    const u = userEvent.setup();
    await u.click(await screen.findByRole("button", { name: "Delete forever Holiday" }));
    expect(calls.some((c) => c.method === "DELETE")).toBe(false);
    const dialog = screen.getByRole("dialog");
    await u.click(within(dialog).getByRole("button", { name: "Delete forever" }));
    await waitFor(() => expect(calls).toContainEqual({ method: "DELETE", path: "/trash/folders/d1" }));
  });

  it("empties in batches after confirmation", async () => {
    const { calls } = setup({ items: [file, folder], emptyResponses: [{ truncated: true }, { truncated: false }] });
    const u = userEvent.setup();
    await u.click(await screen.findByRole("button", { name: "Empty trash" }));
    const dialog = screen.getByRole("dialog");
    expect(dialog).toHaveTextContent("2 items");
    expect(dialog).toHaveTextContent("can't be undone");
    await u.click(within(dialog).getByRole("button", { name: "Empty trash" }));
    await waitFor(() => expect(calls.filter((c) => c.method === "DELETE" && c.path === "/buckets/b1/trash")).toHaveLength(2));
    expect(await screen.findByText("Trash is empty")).toBeInTheDocument();
  });

  it("hides actions for read-only users and omits retention when disabled", async () => {
    setup({ items: [{ ...file, purgeAt: null }], permission: "READ_ONLY" });
    expect(await screen.findByText("beach.jpg")).toBeInTheDocument();
    expect(screen.queryByRole("button", { name: /Restore|Delete forever|Empty trash/ })).not.toBeInTheDocument();
    expect(screen.queryByText(/deleted for good after/)).not.toBeInTheDocument();
  });

  it("offers read-write users file actions and hides folder and empty actions", async () => {
    setup({ items: [file, folder, { ...file, id: "f2", name: "other.txt", trashedBy: { id: "u2", name: "Sam" } }], permission: "READ_WRITE" });
    expect(await screen.findByRole("button", { name: "Restore beach.jpg" })).toBeInTheDocument();
    expect(screen.queryByRole("button", { name: "Restore Holiday" })).not.toBeInTheDocument();
    expect(screen.queryByRole("button", { name: "Restore other.txt" })).not.toBeInTheDocument();
    expect(screen.queryByRole("button", { name: "Empty trash" })).not.toBeInTheDocument();
  });

  it("stops emptying when a truncated batch makes no progress", async () => {
    const failed = [{ id: "f1", path: "beach.jpg", error: "unavailable" }];
    const { calls } = setup({ items: [file], emptyResponses: [{ truncated: true, deletedFiles: 0, deletedFolders: 0, failed }] });
    const u = userEvent.setup();
    await u.click(await screen.findByRole("button", { name: "Empty trash" }));
    await u.click(within(screen.getByRole("dialog")).getByRole("button", { name: "Empty trash" }));
    await waitFor(() => expect(toast.warning).toHaveBeenCalledWith("1 item couldn't be deleted: beach.jpg"));
    expect(calls.filter((c) => c.method === "DELETE")).toHaveLength(1);
  });

  it("links to the current bucket's trash from the sidebar", async () => {
    const { router } = setup({ path: "/b/b1" });
    const link = await screen.findByRole("link", { name: "Trash" });
    expect(link).toHaveAttribute("href", "/b/b1/trash");
    await userEvent.setup().click(link);
    await waitFor(() => expect(router.state.location.pathname).toBe("/b/b1/trash"));
  });

  it("shows the empty state and redirects the sidebar route", async () => {
    const { router } = setup({ path: "/trash" });
    expect(await screen.findByText("Trash is empty")).toBeInTheDocument();
    expect(router.state.location.pathname).toBe("/b/b1/trash");
  });

  it("redirects to home without buckets", async () => {
    const { router } = setup({ path: "/trash", noBuckets: true });
    await waitFor(() => expect(router.state.location.pathname).toBe("/"));
  });

  it("warns about paths on a partial purge", async () => {
    setup({ items: [folder], purgeResponse: { trashed: true, deletedFiles: 1, deletedFolders: 0, failed: [{ id: "f2", path: "Holiday/a.jpg", error: "failed" }] } });
    const u = userEvent.setup();
    await u.click(await screen.findByRole("button", { name: "Delete forever Holiday" }));
    await u.click(within(screen.getByRole("dialog")).getByRole("button", { name: "Delete forever" }));
    await waitFor(() => expect(toast.warning).toHaveBeenCalledWith("1 item couldn't be deleted: Holiday/a.jpg"));
  });
});
