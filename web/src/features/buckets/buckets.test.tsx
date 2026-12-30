import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { RouterProvider, createMemoryHistory } from "@tanstack/react-router";
import { render, screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { toast } from "sonner";

import type { Bucket, CORSResult } from "@/api/buckets";
import { createAppRouter } from "@/routes";

vi.mock("sonner", () => ({ toast: { success: vi.fn(), error: vi.fn() }, Toaster: () => null }));

const json = (status: number, body: unknown) =>
  new Response(JSON.stringify(body), { status, headers: { "Content-Type": "application/json" } });

const alice = { id: "u1", email: "alice@example.com", name: "Alice Doe", isAdmin: true };

function bucket(id: string, name: string, over: Partial<Bucket> = {}): Bucket {
  return {
    id,
    name,
    bucket: name,
    endpoint: "acct.r2.cloudflarestorage.com",
    region: "auto",
    provider: "CLOUDFLARE",
    accessKeyHint: "AKIA…1234",
    access: { role: "owner", permission: "FULL_ACCESS" },
    team: null,
    createdAt: "2026-01-01T00:00:00Z",
    updatedAt: "2026-01-01T00:00:00Z",
    ...over,
  };
}

type Call = { method: string; path: string; body?: unknown };

type Opts = {
  buckets?: Bucket[];
  perBucket?: { id: string; bytes: number }[];
  verify?: Response;
  create?: { bucket: Bucket; cors: CORSResult };
  createFails?: Response;
  imports?: (Response | ((signal: AbortSignal) => Promise<Response>))[];
};

function mockApi(o: Opts = {}) {
  let buckets = o.buckets ?? [];
  let synced = false;
  const calls: Call[] = [];
  vi.stubGlobal(
    "fetch",
    vi.fn(async (input: RequestInfo | URL, init?: RequestInit) => {
      const path = String(input).replace("/api/v2", "");
      const method = init?.method ?? "GET";
      const body = typeof init?.body === "string" ? JSON.parse(init.body) : undefined;
      calls.push({ method, path, body });
      if (path === "/auth/setup") return json(200, { needsSetup: false, signupsAllowed: true, passwordReset: false });
      if (path === "/auth/me") return json(200, { user: alice });
      if (path === "/buckets" && method === "GET") return json(200, { buckets });
      if (path === "/stats") {
        const per = o.perBucket ?? buckets.map((b) => ({ id: b.id, bytes: 10 }));
        return json(200, {
          stats: {
            bytes: per.reduce((n, b) => n + b.bytes, 0),
            files: 12408,
            perBucket: per.map((b) => ({ ...b, name: b.id, files: 1, folders: 0, trash: { files: 0, bytes: 0 } })),
          },
        });
      }
      if (path === "/buckets/verify") return o.verify ?? json(200, { ok: true });
      if (path === "/buckets" && method === "POST") {
        if (o.createFails) return o.createFails;
        const made = o.create ?? { bucket: bucket("b1", body.bucket), cors: { applied: true } };
        buckets = [...buckets, made.bucket];
        return json(201, made);
      }
      if (/^\/buckets\/[^/]+\/cors$/.test(path)) return json(200, { applied: true, origins: [window.location.origin] });
      if (path === "/buckets/b1/import" && method === "POST") {
        const next = o.imports?.shift();
        if (typeof next === "function") return next(init!.signal!);
        if (next?.ok && (await next.clone().json()).importedFolders) synced = true;
        return next ?? json(500, { error: "Unexpected import" });
      }
      if (o.imports && path.startsWith("/buckets/b1/items?")) {
        return json(200, {
          bucket: buckets.find((b) => b.id === "b1"), folder: null, path: [], next: "", files: [],
          folders: synced ? [{ id: "f1", name: "Holiday photos", size: 123, items: 1 }] : [],
        });
      }
      if (/^\/buckets\/[^/]+$/.test(path) && method === "PATCH") return json(200, { bucket: buckets[0] });
      if (/^\/buckets\/[^/]+$/.test(path) && method === "DELETE") {
        buckets = buckets.filter((b) => !path.endsWith(`/${b.id}`));
        return new Response(null, { status: 204 });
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
  return { router, queryClient };
}

beforeAll(() => {
  // jsdom lacks what Radix Select needs.
  Element.prototype.hasPointerCapture ??= () => false;
  Element.prototype.setPointerCapture ??= () => {};
  Element.prototype.releasePointerCapture ??= () => {};
  Element.prototype.scrollIntoView ??= () => {};
});

afterEach(() => {
  vi.unstubAllGlobals();
  vi.clearAllMocks();
});

async function fillConnect(user: ReturnType<typeof userEvent.setup>, provider?: string) {
  const dialog = await screen.findByRole("dialog", { name: "Connect a bucket" });
  if (provider) {
    await user.click(within(dialog).getByRole("combobox", { name: "Provider" }));
    await user.click(await screen.findByRole("option", { name: provider }));
  }
  await user.type(within(dialog).getByLabelText("Bucket"), "photos");
  await user.type(within(dialog).getByLabelText("Endpoint"), "acct.r2.cloudflarestorage.com");
  await user.type(within(dialog).getByLabelText("Access key"), "AKIA1");
  await user.type(within(dialog).getByLabelText("Secret key"), "s3cret");
  return dialog;
}

describe("connect a bucket", () => {
  it("asks before importing, follows partial batches and refreshes the first bucket", async () => {
    const calls = mockApi({
      create: { bucket: bucket("b1", "photos", { hasObjects: true }), cors: { applied: true } },
      imports: [
        json(200, { importedFiles: 1, importedFolders: 1, truncated: true }),
        json(200, { importedFiles: 2, importedFolders: 0, truncated: false }),
      ],
    });
    setup("/");
    const user = userEvent.setup();
    await user.click(await screen.findByRole("button", { name: "Connect a bucket" }));
    const dialog = await fillConnect(user);
    await user.click(within(dialog).getByRole("button", { name: "Connect" }));
    const prompt = await screen.findByRole("dialog", { name: "Sync photos?" });
    expect(within(prompt).getByText(/already contains items/)).toBeInTheDocument();
    expect(calls.some((c) => c.path.endsWith("/import"))).toBe(false);
    await user.click(within(prompt).getByRole("button", { name: "Sync bucket" }));
    expect(await screen.findByText("Holiday photos")).toBeInTheDocument();
    expect(calls.filter((c) => c.path === "/buckets/b1/import" && c.method === "POST")).toHaveLength(2);
    expect(toast.success).toHaveBeenCalledWith("Added 3 files and 1 folder to photos");
  });

  it("allows skipping sync after CORS help without importing anything", async () => {
    const calls = mockApi({
      create: { bucket: bucket("b1", "photos", { hasObjects: true }), cors: { applied: false } },
    });
    const { router } = setup("/");
    const user = userEvent.setup();
    await user.click(await screen.findByRole("button", { name: "Connect a bucket" }));
    const dialog = await fillConnect(user);
    await user.click(within(dialog).getByRole("button", { name: "Connect" }));
    await user.click(await screen.findByRole("button", { name: "Done" }));
    await user.click(await screen.findByRole("button", { name: "Not now" }));
    expect(screen.queryByRole("dialog")).toBeNull();
    expect(router.state.location.pathname).toBe("/b/b1");
    expect(calls.some((c) => c.path.endsWith("/import"))).toBe(false);
  });

  it("posts the exact input, toasts and lands on the new bucket", async () => {
    const calls = mockApi({
      buckets: [bucket("b0", "other")],
      create: { bucket: bucket("b1", "photos", { hasObjects: false }), cors: { applied: true } },
    });
    const { router } = setup("/b/b0");
    const user = userEvent.setup();
    await user.click(await screen.findByRole("button", { name: "Connect bucket" }));
    const dialog = await fillConnect(user);
    await user.click(within(dialog).getByRole("button", { name: "Connect" }));
    await waitFor(() => expect(router.state.location.pathname).toBe("/b/b1"));
    expect(calls.find((c) => c.method === "POST" && c.path === "/buckets")?.body).toEqual({
      bucket: "photos",
      endpoint: "acct.r2.cloudflarestorage.com",
      provider: "",
      accessKey: "AKIA1",
      secretKey: "s3cret",
    });
    expect(toast.success).toHaveBeenCalledWith("Connected photos");
    await waitFor(() => expect(screen.queryByRole("dialog")).toBeNull());
    expect(calls.some((c) => c.path.endsWith("/import"))).toBe(false);
  });

  it("Check connection shows a tick on success", async () => {
    mockApi({ buckets: [bucket("b0", "other")] });
    setup("/b/b0");
    const user = userEvent.setup();
    await user.click(await screen.findByRole("button", { name: "Connect bucket" }));
    const dialog = await fillConnect(user);
    await user.click(within(dialog).getByRole("button", { name: "Check connection" }));
    expect(await within(dialog).findByText(/✓ Connection works/)).toBeInTheDocument();
  });

  it("shows a 422 message and stays open", async () => {
    mockApi({
      buckets: [bucket("b0", "other")],
      createFails: json(422, { error: "The access key was rejected", code: "bad_access_key" }),
    });
    const { router } = setup("/b/b0");
    const user = userEvent.setup();
    await user.click(await screen.findByRole("button", { name: "Connect bucket" }));
    const dialog = await fillConnect(user);
    await user.click(within(dialog).getByRole("button", { name: "Connect" }));
    expect(await within(dialog).findByText("The access key was rejected")).toBeInTheDocument();
    expect(screen.getByRole("dialog", { name: "Connect a bucket" })).toBeInTheDocument();
    expect(router.state.location.pathname).toBe("/b/b0");
  });

  it("shows manual CORS steps with the page origin for a provider without a CORS API", async () => {
    mockApi({
      buckets: [bucket("b0", "other")],
      create: {
        bucket: bucket("b1", "photos", { provider: "BACKBLAZE" }),
        cors: { applied: false, reason: "This provider does not support setting CORS through the S3 API." },
      },
    });
    setup("/b/b0");
    const user = userEvent.setup();
    await user.click(await screen.findByRole("button", { name: "Connect bucket" }));
    const dialog = await fillConnect(user, "Backblaze B2");
    await user.click(within(dialog).getByRole("button", { name: "Connect" }));
    expect(await screen.findByText(window.location.origin)).toBeInTheDocument();
    await user.keyboard("{Escape}");
    expect(screen.getByRole("dialog", { name: "Connected photos" })).toBeInTheDocument();
    expect(screen.getByText("GET, PUT, HEAD")).toBeInTheDocument();
    expect(screen.getByText(/open the bucket's CORS Rules/)).toBeInTheDocument();
    expect(screen.queryByRole("button", { name: "Allow uploads" })).toBeNull();
    await user.click(screen.getByRole("button", { name: "Done" }));
    await waitFor(() => expect(screen.queryByRole("dialog")).toBeNull());
  });

  it("offers Allow uploads for a generic provider and posts to the cors endpoint", async () => {
    const calls = mockApi({
      buckets: [bucket("b0", "other")],
      create: {
        bucket: bucket("b1", "photos", { provider: undefined }),
        cors: { applied: false, reason: "Access denied while setting CORS" },
      },
    });
    setup("/b/b0");
    const user = userEvent.setup();
    await user.click(await screen.findByRole("button", { name: "Connect bucket" }));
    const dialog = await fillConnect(user);
    await user.click(within(dialog).getByRole("button", { name: "Connect" }));
    expect(await screen.findByText("This bucket doesn't allow uploads from this address.")).toBeInTheDocument();
    expect(screen.getByText("Access denied while setting CORS")).toBeInTheDocument();
    await user.click(screen.getByRole("button", { name: "Allow uploads" }));
    await waitFor(() => expect(calls).toContainEqual(expect.objectContaining({ method: "POST", path: "/buckets/b1/cors" })));
    await waitFor(() => expect(screen.queryByRole("dialog")).toBeNull());
  });

  it("the empty home offers Connect a bucket", async () => {
    mockApi();
    setup("/");
    const user = userEvent.setup();
    await user.click(await screen.findByRole("button", { name: "Connect a bucket" }));
    expect(await screen.findByRole("dialog", { name: "Connect a bucket" })).toBeInTheDocument();
  });
});

describe("edit and remove", () => {
  async function openMenu(user: ReturnType<typeof userEvent.setup>, name: string, item: string) {
    await user.click(await screen.findByRole("button", { name: `Options for ${name}` }));
    await user.click(await screen.findByRole("menuitem", { name: item }));
  }

  it("stops a running scan and refreshes folders imported before cancellation", async () => {
    const aborted = vi.fn();
    const calls = mockApi({
      buckets: [bucket("b1", "photos")],
      imports: [
        json(200, { importedFiles: 0, importedFolders: 1, truncated: true }),
        (signal) => new Promise((_, reject) => {
          signal.addEventListener("abort", () => {
            aborted();
            reject(signal.reason);
          });
        }),
      ],
    });
    setup("/b/b1");
    const user = userEvent.setup();
    await openMenu(user, "photos", "Resync bucket");
    await user.click(await screen.findByRole("button", { name: "Resync bucket" }));
    expect(await screen.findByText(/Scanning for more/)).toBeInTheDocument();
    expect(screen.getByRole("button", { name: "Syncing…" })).toBeDisabled();
    await user.click(screen.getByRole("button", { name: "Stop sync" }));
    expect(aborted).toHaveBeenCalledTimes(1);
    expect(await screen.findByText("Holiday photos")).toBeInTheDocument();
    expect(calls.filter((c) => c.path.endsWith("/import"))).toHaveLength(2);
    expect(toast.success).not.toHaveBeenCalled();
  });

  it("syncs later from the owner menu and lets the user retry without reconnecting", async () => {
    const calls = mockApi({
      buckets: [bucket("b1", "photos")],
      imports: [
        json(502, { error: "Storage unavailable" }),
        json(200, { importedFiles: 0, importedFolders: 0, truncated: true }),
        json(200, { importedFiles: 0, importedFolders: 0, truncated: false }),
      ],
    });
    setup("/b/b1");
    const user = userEvent.setup();
    await openMenu(user, "photos", "Resync bucket");
    await user.click(await screen.findByRole("button", { name: "Resync bucket" }));
    expect(await screen.findByRole("alert")).toHaveTextContent("Storage unavailable");
    await user.click(screen.getByRole("button", { name: "Try again" }));
    expect(await screen.findByRole("alert")).toHaveTextContent("scan stopped");
    expect(calls.filter((c) => c.path.endsWith("/import"))).toHaveLength(2);
    await user.click(screen.getByRole("button", { name: "Try again" }));
    await waitFor(() => expect(screen.queryByRole("dialog")).toBeNull());
    expect(toast.success).toHaveBeenCalledWith("photos is up to date");
    expect(calls.some((c) => c.path === "/buckets" && c.method === "POST")).toBe(false);
  });

  it("resyncs a bucket from the menu and reports restored dates", async () => {
    const calls = mockApi({
      buckets: [bucket("b1", "photos")],
      imports: [
        json(200, { importedFiles: 0, importedFolders: 0, retimedFiles: 4, truncated: true }),
        json(200, { importedFiles: 1, importedFolders: 0, retimedFiles: 1, truncated: false }),
      ],
    });
    setup("/b/b1");
    const user = userEvent.setup();
    await openMenu(user, "photos", "Resync bucket");
    const dialog = await screen.findByRole("dialog", { name: "Resync photos?" });
    expect(within(dialog).getByText(/get back their original date/)).toBeInTheDocument();
    await user.click(within(dialog).getByRole("button", { name: "Resync bucket" }));
    await waitFor(() => expect(screen.queryByRole("dialog")).toBeNull());
    expect(calls.filter((c) => c.path === "/buckets/b1/import" && c.method === "POST")).toHaveLength(2);
    expect(toast.success).toHaveBeenCalledWith("Added 1 file and 0 folders to photos and restored the original dates of 5 files");
  });

  it("Edit with only the region changed PATCHes just the region", async () => {
    const calls = mockApi({ buckets: [bucket("b1", "photos-r2")] });
    setup("/b/b1");
    const user = userEvent.setup();
    await openMenu(user, "photos-r2", "Edit");
    const dialog = await screen.findByRole("dialog", { name: "Edit photos-r2" });
    expect(within(dialog).getByLabelText("Endpoint")).toHaveValue("acct.r2.cloudflarestorage.com");
    expect(within(dialog).getByLabelText("Access key")).toHaveAttribute("placeholder", "Leave blank to keep the current key");
    const region = within(dialog).getByLabelText(/^Region/);
    await user.clear(region);
    await user.type(region, "eu-west-1");
    await user.click(within(dialog).getByRole("button", { name: "Save" }));
    await waitFor(() => expect(calls.find((c) => c.method === "PATCH")).toBeDefined());
    expect(calls.find((c) => c.method === "PATCH")).toMatchObject({ path: "/buckets/b1", body: { region: "eu-west-1" } });
    expect(JSON.stringify(calls.find((c) => c.method === "PATCH")?.body)).toBe('{"region":"eu-west-1"}');
    await waitFor(() => expect(screen.queryByRole("dialog")).toBeNull());
  });

  it("Remove shows the fixed copy, deletes and goes home", async () => {
    const calls = mockApi({ buckets: [bucket("b1", "photos-r2")] });
    const { router } = setup("/b/b1");
    const user = userEvent.setup();
    await openMenu(user, "photos-r2", "Remove");
    const dialog = await screen.findByRole("dialog", { name: "Remove photos-r2?" });
    expect(within(dialog).getByText("Files stay in your bucket. FlexiBuckets only forgets this connection.")).toBeInTheDocument();
    await user.click(within(dialog).getByRole("button", { name: "Remove bucket" }));
    await waitFor(() => expect(calls).toContainEqual(expect.objectContaining({ method: "DELETE", path: "/buckets/b1" })));
    await waitFor(() => expect(router.state.location.pathname).toBe("/"));
    expect(await screen.findByRole("button", { name: "Connect a bucket" })).toBeInTheDocument();
  });

  it("removing another bucket keeps the current folder open", async () => {
    const calls = mockApi({ buckets: [bucket("b1", "photos-r2"), bucket("b2", "backups")] });
    const { router } = setup("/b/b1?folder=f1");
    const user = userEvent.setup();
    await openMenu(user, "backups", "Remove");
    const dialog = await screen.findByRole("dialog", { name: "Remove backups?" });
    await user.click(within(dialog).getByRole("button", { name: "Remove bucket" }));
    await waitFor(() => expect(calls).toContainEqual(expect.objectContaining({ method: "DELETE", path: "/buckets/b2" })));
    await waitFor(() => expect(screen.queryByRole("dialog")).toBeNull());
    expect(router.state.location.href).toBe("/b/b1?folder=f1");
  });

  it("a team bucket has no options menu", async () => {
    mockApi({
      buckets: [bucket("b1", "shared-b2", { access: { role: "team", permission: "READ_WRITE" }, team: { id: "t1", name: "Crew" } })],
    });
    setup("/b/b1");
    expect(await screen.findByRole("link", { name: /shared-b2/ })).toBeInTheDocument();
    expect(screen.queryByRole("button", { name: /Options for/ })).toBeNull();
  });
});

describe("sidebar and storage bar", () => {
  it("/ with buckets lands on the first one and marks it active", async () => {
    mockApi({ buckets: [bucket("b1", "photos-r2"), bucket("b2", "backups-b2")] });
    const { router } = setup("/");
    await waitFor(() => expect(router.state.location.pathname).toBe("/b/b1"));
    expect(await screen.findByRole("link", { name: /photos-r2/ })).toHaveAttribute("href", "/b/b1");
    expect(screen.getByRole("link", { name: /backups-b2/ })).toHaveAttribute("href", "/b/b2");
    await waitFor(() => expect(screen.getByRole("link", { name: /photos-r2/ })).toHaveAttribute("aria-current", "page"));
  });

  it("shows the current bucket's share of the total", async () => {
    mockApi({
      buckets: [bucket("b1", "photos-r2"), bucket("b2", "backups-b2")],
      perBucket: [{ id: "b1", bytes: 30 }, { id: "b2", bytes: 10 }],
    });
    setup("/b/b2");
    expect(await screen.findByText("in backups-b2")).toBeInTheDocument();
    expect(screen.getByTestId("storage-fill")).toHaveStyle({ width: "25%" });
  });

  it("falls back to the first bucket off a bucket route", async () => {
    mockApi({
      buckets: [bucket("b1", "photos-r2"), bucket("b2", "backups-b2")],
      perBucket: [{ id: "b1", bytes: 30 }, { id: "b2", bytes: 10 }],
    });
    setup("/nope");
    expect(await screen.findByText("in photos-r2")).toBeInTheDocument();
    expect(screen.getByTestId("storage-fill")).toHaveStyle({ width: "75%" });
  });

  it("hides the storage bar when there are no buckets", async () => {
    mockApi();
    setup("/");
    await screen.findByText("No buckets yet");
    expect(screen.queryByTestId("storage-fill")).toBeNull();
    expect(screen.queryByText(/ · .* files/)).toBeNull();
  });
});

describe("syncSummary", () => {
  it("says what was added and which dates were restored", async () => {
    const { syncSummary } = await import("./sync-dialog");
    expect(syncSummary("photos", 0, 0, 0)).toBe("photos is up to date");
    expect(syncSummary("photos", 2, 1, 0)).toBe("Added 2 files and 1 folder to photos");
    expect(syncSummary("photos", 0, 0, 1)).toBe("Restored the original date of 1 file in photos");
    expect(syncSummary("photos", 1, 0, 3)).toBe("Added 1 file and 0 folders to photos and restored the original dates of 3 files");
  });
});
