import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { RouterProvider, createMemoryHistory } from "@tanstack/react-router";
import { render, screen, waitFor } from "@testing-library/react";
import userEvent from "@testing-library/user-event";

import type { FileItem } from "@/api/files";
import { createAppRouter } from "@/routes";

const json = (body: unknown) => new Response(JSON.stringify(body), { headers: { "Content-Type": "application/json" } });
const access = { role: "owner", permission: "FULL_ACCESS" };
const bucket = { id: "b1", name: "photos", access };
const file = (id: string): FileItem => ({ id, bucketId: "b1", folderId: "d1", name: `${id}.txt`, type: "text/plain", size: 10, key: id, uploadedById: "u1", uploadedBy: "Ada", share: null, createdAt: "2026-01-01T00:00:00Z", updatedAt: "2026-01-01T00:00:00Z" });

function setup(path = "/b/b1", count = 1) {
  vi.stubGlobal("fetch", vi.fn(async (input: RequestInfo | URL) => {
    const url = new URL(String(input), "http://localhost");
    const p = url.pathname.replace("/api/v2", "");
    if (p === "/auth/setup") return json({ needsSetup: false });
    if (p === "/auth/me") return json({ user: { id: "u1", name: "Ada", email: "a@example.com" } });
    if (p === "/buckets") return json({ buckets: [bucket] });
    if (p === "/stats") return json({ stats: { bytes: 0, files: 0, perBucket: [] } });
    if (p === "/buckets/b1/search") return json({ bucket, folders: [], files: Array.from({ length: count }, (_, i) => file(`f${i + 1}`)) });
    if (p === "/buckets/b1/items") return json({ bucket, folder: null, path: [], folders: [], files: [], next: "" });
    if (p === "/files/f1") return json({ file: { ...file("f1"), bucket, path: [] } });
    return new Response(null, { status: 404 });
  }));
  const client = new QueryClient({ defaultOptions: { queries: { retry: false } } });
  const router = createAppRouter(client, createMemoryHistory({ initialEntries: [path] }));
  render(<QueryClientProvider client={client}><RouterProvider router={router} /></QueryClientProvider>);
  return router;
}

afterEach(() => vi.unstubAllGlobals());

it("submits a bucket search and opens a result in its folder", async () => {
  const router = setup();
  const u = userEvent.setup();
  const input = await screen.findByPlaceholderText("Search photos");
  await u.type(input, "goa{Enter}");
  await waitFor(() => expect(router.state.location.href).toBe("/b/b1/search?q=goa"));
  expect(await screen.findByRole("heading", { name: "Results for “goa”" })).toBeInTheDocument();
  await u.click(await screen.findByRole("link", { name: "f1.txt" }));
  await waitFor(() => expect(router.state.location.search).toMatchObject({ folder: "d1", file: "f1" }));
});

it("notes the 200 result limit", async () => {
  setup("/b/b1/search?q=goa", 200);
  expect(await screen.findByText("Showing the first 200. Try a longer search.")).toBeInTheDocument();
});

it("shows the empty search result", async () => {
  setup("/b/b1/search?q=missing", 0);
  expect(await screen.findByText("Nothing matches “missing”")).toBeInTheDocument();
});
