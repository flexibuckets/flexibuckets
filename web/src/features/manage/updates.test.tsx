import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { fireEvent, render, screen, waitFor } from "@testing-library/react";

import { Updates, type Updater } from "./updates";

const json = (body: unknown, status = 200) => new Response(JSON.stringify(body), { status, headers: { "Content-Type": "application/json" } });
const release = (updater: Partial<Updater>) => ({
  release: { currentVersion: "2.0.02", latestVersion: "2.0.03", updateAvailable: true, releaseNotes: "Faster uploads", htmlUrl: "https://example.com/r", publishedAt: "",
    howToUpdate: "Set APP_VERSION and run docker compose pull app.", updater: { installed: true, running: true, state: "idle", ...updater } },
});

function setup(updater: Partial<Updater>) {
  const calls: { path: string; method: string; body?: string }[] = [];
  vi.stubGlobal("fetch", vi.fn(async (input: RequestInfo | URL, init?: RequestInit) => {
    const path = String(input).replace("/api/v2", "");
    calls.push({ path, method: init?.method ?? "GET", body: init?.body as string | undefined });
    if (path.startsWith("/admin/updates/auto")) return json({ autoUpgrade: { enabled: false, hour: 3 } });
    if (path === "/admin/updates/apply") return json({ updater: { installed: true, running: true, state: "idle", requested: "2.0.03" } }, 202);
    if (path === "/admin/updates/status") return json({ currentVersion: "2.0.02", updater: { installed: true, running: true, state: "pulling", version: "2.0.03" } });
    if (path.startsWith("/admin/updates")) return json(release(updater));
    return json({});
  }));
  const qc = new QueryClient({ defaultOptions: { queries: { retry: false } } });
  render(<QueryClientProvider client={qc}><Updates /></QueryClientProvider>);
  return calls;
}

afterEach(() => vi.unstubAllGlobals());

describe("Updates", () => {
  it("upgrades through the updater after the admin confirms, then shows progress", async () => {
    const calls = setup({});
    vi.spyOn(window, "confirm").mockReturnValue(true);
    fireEvent.click(await screen.findByRole("button", { name: "Upgrade to 2.0.03" }));
    await waitFor(() => expect(calls.some((c) => c.path === "/admin/updates/apply" && c.method === "POST" && c.body === JSON.stringify({ version: "2.0.03" }))).toBe(true));
    expect(await screen.findByRole("status")).toHaveTextContent("Downloading 2.0.03");
    expect(screen.queryByRole("button", { name: "Upgrade to 2.0.03" })).not.toBeInTheDocument();
  });

  it("turns on automatic upgrades at an hour", async () => {
    const calls = setup({});
    fireEvent.click(await screen.findByRole("checkbox", { name: "Install new releases automatically" }));
    await waitFor(() => expect(calls.some((c) => c.path === "/admin/updates/auto" && c.method === "PUT" && c.body === JSON.stringify({ enabled: true, hour: 3 }))).toBe(true));
  });

  it("gives instructions when there is no updater", async () => {
    setup({ installed: false, running: false });
    expect(await screen.findByText(/Set APP_VERSION/)).toBeInTheDocument();
    expect(screen.queryByRole("button", { name: /Upgrade to/ })).not.toBeInTheDocument();
    expect(screen.queryByRole("checkbox")).not.toBeInTheDocument();
  });

  it("says when the updater is stopped and shows the last failure", async () => {
    setup({ running: false, state: "failed", version: "2.0.03", message: "Could not download version 2.0.03" });
    expect(await screen.findByText(/updater container isn't running/)).toBeInTheDocument();
    expect(screen.getByRole("alert")).toHaveTextContent("Could not download version 2.0.03");
    expect(screen.queryByRole("button", { name: /Upgrade to/ })).not.toBeInTheDocument();
  });
});
