import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { RouterProvider, createMemoryHistory } from "@tanstack/react-router";
import { render, screen, waitFor } from "@testing-library/react";
import userEvent from "@testing-library/user-event";

import type { FileItem } from "@/api/files";
import { createAppRouter } from "@/routes";

const json = (body: unknown) => new Response(JSON.stringify(body), { headers: { "Content-Type": "application/json" } });
const bucket = { id: "b1", name: "photos", access: { role: "owner", permission: "FULL_ACCESS" } };
function setup(type: string, name: string) {
  const file = (id: string): FileItem => ({ id, bucketId: "b1", folderId: null, name: id === "f1" ? name : "z.txt", type: id === "f1" ? type : "text/plain", size: 10, key: id, uploadedById: "u1", uploadedBy: "Ada", share: null, createdAt: "2026-01-01T00:00:00Z", updatedAt: "2026-01-01T00:00:00Z" });
  vi.stubGlobal("fetch", vi.fn(async (input: RequestInfo | URL) => {
    const url = new URL(String(input), "http://localhost");
    const p = url.pathname.replace("/api/v2", "");
    if (p === "/auth/setup") return json({ needsSetup: false });
    if (p === "/auth/me") return json({ user: { id: "u1", name: "Ada", email: "a@example.com" } });
    if (p === "/buckets") return json({ buckets: [bucket] });
    if (p === "/stats") return json({ stats: { bytes: 0, files: 0, perBucket: [] } });
    if (p === "/buckets/b1/items") return json({ bucket, folder: null, path: [], folders: [], files: [file("f1"), file("f2")], next: "" });
    if (/^\/files\/f[12]$/.test(p)) return json({ file: { ...file(p.split("/")[2]), bucket, path: [] } });
    if (p.endsWith("/download")) return json({ url: "https://storage.example/secret", name });
    if (url.origin === "https://storage.example") return new Response("hello text");
    return new Response(null, { status: 404 });
  }));
  const client = new QueryClient({ defaultOptions: { queries: { retry: false } } });
  const router = createAppRouter(client, createMemoryHistory({ initialEntries: ["/b/b1?file=f1"] }));
  render(<QueryClientProvider client={client}><RouterProvider router={router} /></QueryClientProvider>);
  return router;
}
afterEach(() => vi.unstubAllGlobals());

it.each([["image/jpeg", "photo.jpg", "img"], ["application/pdf", "doc.pdf", "iframe"]])("previews %s", async (type, name, tag) => {
  setup(type, name);
  const element = await screen.findByTestId("preview-media");
  expect(element.tagName.toLowerCase()).toBe(tag);
  expect(element).toHaveAttribute("src", "/api/v2/files/f1/download?redirect=1&inline=1");
});

it("fetches text from the signed URL", async () => {
  setup("text/plain", "a.txt");
  expect(await screen.findByText("hello text")).toBeInTheDocument();
});

it("offers a download for unsupported files", async () => {
  setup("application/zip", "a.zip");
  expect(await screen.findByText("No preview for this file type")).toBeInTheDocument();
  expect(screen.getByRole("link", { name: "Download" })).toHaveAttribute("href", "/api/v2/files/f1/download?redirect=1");
});

it("moves in sorted order and closes with Escape", async () => {
  const router = setup("image/jpeg", "a.jpg");
  await screen.findByTestId("preview-media");
  const u = userEvent.setup();
  await u.keyboard("{ArrowRight}");
  await waitFor(() => expect(router.state.location.search).toMatchObject({ file: "f2" }));
  await u.keyboard("{Escape}");
  await waitFor(() => expect(router.state.location.search).not.toHaveProperty("file", "f2"));
});
