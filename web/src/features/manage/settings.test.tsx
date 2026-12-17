import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { render, screen, waitFor } from "@testing-library/react";

import { SettingsPage } from "./settings";

const json = (body: unknown) => new Response(JSON.stringify(body), { status: 200, headers: { "Content-Type": "application/json" } });

beforeEach(() => {
  vi.stubGlobal("fetch", vi.fn(async (input: RequestInfo | URL) => {
    const path = String(input).replace("/api/v2", "");
    if (path === "/auth/me") return json({ user: { id: "u1", email: "a@x.io", name: "A", isAdmin: true } });
    if (path === "/api-keys") return json({ apiKeys: [] });
    return json({});
  }));
});
afterEach(() => vi.unstubAllGlobals());

describe("SettingsPage", () => {
  it("shows its sections as tabs with readable names and marks the open one", async () => {
    const qc = new QueryClient({ defaultOptions: { queries: { retry: false } } });
    render(<QueryClientProvider client={qc}><SettingsPage section="api-keys" /></QueryClientProvider>);

    await waitFor(() => expect(screen.getByRole("link", { name: "Health" })).toBeInTheDocument());
    const names = ["Profile", "Devices", "API keys", "Webhooks", "Instance", "Email", "Backups", "Health"];
    expect(screen.getAllByRole("link").map((a) => a.textContent)).toEqual(names);

    const current = screen.getByRole("link", { name: "API keys" });
    expect(current).toHaveAttribute("aria-current", "page");
    expect(current).toHaveAttribute("href", "/settings/api-keys");
    expect(current.className).toContain("border-accent");
    const other = screen.getByRole("link", { name: "Devices" });
    expect(other).not.toHaveAttribute("aria-current");
    expect(other.className).toContain("border-transparent");
  });
});
