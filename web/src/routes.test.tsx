import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { RouterProvider, createMemoryHistory } from "@tanstack/react-router";
import { render, screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { createAppRouter, handleUnauthorized } from "./routes";

type Mock = {
  user?: { id: string; email: string; name?: string; isAdmin: boolean } | null;
  needsSetup?: boolean;
  buckets?: { id: string; name: string; access: { role: string; permission: string } }[];
  stats?: unknown;
  statsFails?: boolean;
  bucketsFail?: boolean;
  networkDown?: boolean;
  crash?: boolean;
};

const json = (status: number, body: unknown) =>
  new Response(JSON.stringify(body), { status, headers: { "Content-Type": "application/json" } });

const defaultStats = {
  bytes: 38.2 * 1024 ** 3,
  files: 12408,
  perBucket: [
    { id: "1", name: "photos-r2", files: 12000, folders: 3, bytes: 19.1 * 1024 ** 3, trash: { files: 0, bytes: 0 } },
    { id: "2", name: "backups-b2", files: 408, folders: 1, bytes: 19.1 * 1024 ** 3, trash: { files: 0, bytes: 0 } },
  ],
};

function mockApi(m: Mock = {}) {
  const calls: string[] = [];
  let loggedOut = false;
  const fetchMock = vi.fn(async (input: RequestInfo | URL, init?: RequestInit) => {
    const path = String(input).replace("/api/v2", "");
    calls.push(`${init?.method ?? "GET"} ${path}`);
    if (m.networkDown) throw new TypeError("Failed to fetch");
    if (m.crash) throw new Error("render bug");
    switch (path) {
      case "/auth/setup":
        return json(200, { needsSetup: !!m.needsSetup, signupsAllowed: true, passwordReset: false });
      case "/auth/me":
        return m.user && !loggedOut ? json(200, { user: m.user }) : json(401, { error: "Not signed in" });
      case "/buckets":
        return m.bucketsFail ? json(500, { error: "Buckets unavailable" }) : json(200, { buckets: m.buckets ?? [] });
      case "/stats":
        return m.statsFails ? json(500, { error: "boom" }) : json(200, { stats: m.stats ?? defaultStats });
      case "/auth/logout":
        loggedOut = true;
        return new Response(null, { status: 204 });
      default:
        return json(404, { error: "nope" });
    }
  });
  vi.stubGlobal("fetch", fetchMock);
  return calls;
}

const alice = { id: "u1", email: "alice@example.com", name: "Alice Doe", isAdmin: true };

function setup(path: string) {
  const queryClient = new QueryClient({ defaultOptions: { queries: { retry: false } } });
  const history = createMemoryHistory({ initialEntries: [path] });
  const router = createAppRouter(queryClient, history);
  render(
    <QueryClientProvider client={queryClient}>
      <RouterProvider router={router} />
    </QueryClientProvider>,
  );
  return { router, queryClient };
}

afterEach(() => {
  vi.unstubAllGlobals();
});

it("keeps the shell and retries a failed bucket list on the home route", async () => {
  const state: Mock = { user: alice, bucketsFail: true };
  mockApi(state);
  setup("/");
  expect(await screen.findByText("Buckets unavailable")).toBeInTheDocument();
  state.bucketsFail = false;
  await userEvent.setup().click(screen.getByRole("button", { name: "Try again" }));
  expect(await screen.findByText("Connect your first bucket")).toBeInTheDocument();
});

describe("route guards", () => {
  it("signed-out user on / goes to /signin?next=%2F", async () => {
    mockApi();
    const { router } = setup("/");
    await waitFor(() => expect(router.state.location.href).toBe("/signin?next=%2F"));
  });

  it("needsSetup sends / and /signin to /setup", async () => {
    mockApi({ needsSetup: true });
    const a = setup("/");
    await waitFor(() => expect(a.router.state.location.pathname).toBe("/setup"));
    const b = setup("/signin");
    await waitFor(() => expect(b.router.state.location.pathname).toBe("/setup"));
  });

  it("setup done: /setup goes to /signin", async () => {
    mockApi();
    const { router } = setup("/setup");
    await waitFor(() => expect(router.state.location.pathname).toBe("/signin"));
  });

  it("signed-in user on /signin goes to /", async () => {
    mockApi({ user: alice });
    const { router } = setup("/signin");
    await waitFor(() => expect(router.state.location.pathname).toBe("/"));
    expect(await screen.findByRole("heading", { name: "Your files" })).toBeInTheDocument();
  });

  it("signed-in user on / sees the shell with bucket names and the storage text", async () => {
    const owner = { role: "owner", permission: "FULL_ACCESS" };
    mockApi({
      user: alice,
      buckets: [
        { id: "1", name: "photos-r2", access: owner },
        { id: "2", name: "backups-b2", access: owner },
      ],
    });
    setup("/");
    expect(await screen.findByRole("link", { name: "photos-r2" })).toBeInTheDocument();
    expect(screen.getByRole("link", { name: "backups-b2" })).toBeInTheDocument();
    expect(await screen.findByText(/38.2 GB · 12,408 files/)).toBeInTheDocument();
    expect(screen.getByText("in photos-r2")).toBeInTheDocument();
  });

  it("shows a muted empty state when there are no buckets", async () => {
    mockApi({ user: alice });
    setup("/");
    expect(await screen.findByText("No buckets yet")).toBeInTheDocument();
    expect(screen.getByRole("button", { name: "Upload" })).toHaveAttribute("title", "Connect a bucket first");
  });

  it("hides the storage bar without an error when stats fail", async () => {
    mockApi({ user: alice, statsFails: true });
    setup("/");
    await screen.findByText("No buckets yet");
    await waitFor(() => expect(screen.queryByText(/ · .* files/)).toBeNull());
    expect(screen.queryByRole("alert")).toBeNull();
  });

  it("signed-out deep link keeps path and search in next", async () => {
    mockApi();
    const { router } = setup("/nope/whatever?folder=1");
    await waitFor(() => expect(router.state.location.pathname).toBe("/signin"));
    expect(router.state.location.href).toBe("/signin?next=%2Fnope%2Fwhatever%3Ffolder%3D1");
  });

  it("signed-in unknown route shows Page not found inside the shell", async () => {
    mockApi({ user: alice });
    setup("/nope/whatever?folder=1");
    expect(await screen.findByText("Page not found")).toBeInTheDocument();
    expect(screen.getByRole("link", { name: "Back to Files" })).toHaveAttribute("href", "/");
    expect(screen.getByPlaceholderText("Open a bucket to search")).toBeDisabled();
  });

  it("a network failure shows a message instead of redirecting", async () => {
    mockApi({ networkDown: true });
    const spy = vi.spyOn(console, "error").mockImplementation(() => {});
    const { router } = setup("/");
    expect(await screen.findByText("Can't reach the server. Check your connection and reload.")).toBeInTheDocument();
    expect(router.state.location.pathname).toBe("/");
    spy.mockRestore();
  });

  it("any other error shows a generic message with a reload button", async () => {
    mockApi({ crash: true });
    const spy = vi.spyOn(console, "error").mockImplementation(() => {});
    setup("/");
    expect(await screen.findByText("Something went wrong. Reload the page to try again.")).toBeInTheDocument();
    expect(screen.queryByText(/Can't reach the server/)).not.toBeInTheDocument();
    expect(screen.getByRole("button", { name: "Reload" })).toBeInTheDocument();
    spy.mockRestore();
  });
});

describe("shell", () => {
  it("theme toggle flips data-theme and its label", async () => {
    localStorage.setItem("fb-theme", "paper");
    mockApi({ user: alice });
    setup("/");
    const user = userEvent.setup();
    await user.click(await screen.findByRole("button", { name: "Switch to dark theme" }));
    expect(document.documentElement.dataset.theme).toBe("studio");
    await user.click(screen.getByRole("button", { name: "Switch to light theme" }));
    expect(document.documentElement.dataset.theme).toBe("paper");
  });

  it("sign out calls the API, clears the cache and goes to /signin", async () => {
    const calls = mockApi({ user: alice });
    const { router, queryClient } = setup("/");
    queryClient.setQueryData(["marker"], 1);
    const user = userEvent.setup();
    await user.click(await screen.findByRole("button", { name: "Account menu" }));
    const menu = await screen.findByRole("menu");
    expect(within(menu).getByText("alice@example.com")).toBeInTheDocument();
    await user.click(within(menu).getByRole("menuitem", { name: "Sign out" }));
    await waitFor(() => expect(router.state.location.pathname).toBe("/signin"));
    expect(calls).toContain("POST /auth/logout");
    await waitFor(() => expect(queryClient.getQueryData(["marker"])).toBeUndefined());
  });

  it("links to the sharing and management screens", async () => {
    mockApi({ user: alice });
    setup("/");
    const shared = await screen.findByRole("link", { name: "Shared" });
    expect(shared).toHaveAttribute("href", "/shared");
    expect(await screen.findByRole("link", { name: "Settings" })).toHaveAttribute("href", "/settings");
  });
});

describe("mobile menu", () => {
  it("opens as a labelled dialog, Escape closes it and focus returns to the button", async () => {
    mockApi({ user: alice });
    setup("/");
    const user = userEvent.setup();
    const button = await screen.findByRole("button", { name: "Open menu" });
    await user.click(button);
    const dialog = await screen.findByRole("dialog", { name: "Menu" });
    expect(within(dialog).getByRole("button", { name: "Close menu" })).toBeInTheDocument();
    await user.keyboard("{Escape}");
    await waitFor(() => expect(screen.queryByRole("dialog")).toBeNull());
    await waitFor(() => expect(button).toHaveFocus());
  });

  it("closes when a nav link is clicked", async () => {
    mockApi({ user: alice });
    setup("/");
    const user = userEvent.setup();
    await user.click(await screen.findByRole("button", { name: "Open menu" }));
    const dialog = await screen.findByRole("dialog", { name: "Menu" });
    await user.click(within(dialog).getByRole("link", { name: "Files" }));
    await waitFor(() => expect(screen.queryByRole("dialog")).toBeNull());
  });
});

describe("handleUnauthorized", () => {
  it("clears the cache and goes to /signin with the current path and search", async () => {
    mockApi({ user: alice });
    const { router, queryClient } = setup("/nope/whatever?folder=1");
    await screen.findByText("Page not found");
    mockApi(); // the session is gone now
    handleUnauthorized(queryClient, router);
    await waitFor(() => expect(router.state.location.href).toBe("/signin?next=%2Fnope%2Fwhatever%3Ffolder%3D1"));
    expect(queryClient.getQueryData(["buckets"])).toBeUndefined();
  });

  it("does nothing when already on /signin", async () => {
    mockApi();
    const { router, queryClient } = setup("/signin?next=%2Fx");
    await waitFor(() => expect(router.state.location.pathname).toBe("/signin"));
    queryClient.setQueryData(["marker"], 1);
    handleUnauthorized(queryClient, router);
    expect(queryClient.getQueryData(["marker"])).toBe(1);
    expect(router.state.location.href).toBe("/signin?next=%2Fx");
  });
});
