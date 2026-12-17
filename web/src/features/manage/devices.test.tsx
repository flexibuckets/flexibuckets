import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { fireEvent, render, screen, waitFor } from "@testing-library/react";

import { DevicesPage } from "./devices";
import { pairLink } from "./pair-link";

const json = (body: unknown) => new Response(JSON.stringify(body), { status: 200, headers: { "Content-Type": "application/json" } });

const device = (over: Record<string, unknown> = {}) =>
  ({ id: "d1", name: "Pixel", platform: "android", userId: "u1", userEmail: "a@x.io", lastSeen: null, revokedAt: null, scope: null, progress: null, canRead: false, ...over });

function mockApi(devices: unknown[]) {
  const fetchMock = vi.fn(async (input: RequestInfo | URL, init?: RequestInit) => {
    const path = String(input).replace("/api/v2", "");
    if (path === "/auth/me") return json({ user: { id: "u1", email: "a@x.io", isAdmin: false } });
    if (path === "/devices") return json({ devices });
    if (path === "/devices/policies") return json({ policies: [] });
    if (path === "/devices/pairings" && init?.method === "POST") return json({ code: "abc" });
    if (path.endsWith("/read") && init?.method === "PATCH") return new Response(null, { status: 204 });
    return new Response("{}", { status: 404 });
  });
  vi.stubGlobal("fetch", fetchMock);
  return fetchMock;
}

function renderPage() {
  const qc = new QueryClient({ defaultOptions: { queries: { retry: false } } });
  return render(<QueryClientProvider client={qc}><DevicesPage /></QueryClientProvider>);
}

afterEach(() => vi.unstubAllGlobals());

describe("pairLink", () => {
  it("encodes the server and code", () => {
    expect(pairLink("https://files.example.com", "ab-c_d")).toBe("flexibuckets://pair?server=https%3A%2F%2Ffiles.example.com&code=ab-c_d");
  });
});

describe("DevicesPage", () => {
  it("toggles browsing for an owned device", async () => {
    const fetchMock = mockApi([device()]);
    renderPage();
    const box = await screen.findByRole("checkbox", { name: "Allow browsing from this device" });
    expect(box).not.toBeChecked();
    fireEvent.click(box);
    await waitFor(() => {
      const call = fetchMock.mock.calls.find(([u, i]) => String(u).endsWith("/devices/d1/read") && i?.method === "PATCH");
      expect(call).toBeTruthy();
      expect(JSON.parse(String(call![1]!.body))).toEqual({ canRead: true });
    });
  });

  it("shows a QR code and origin after generating a code", async () => {
    mockApi([]);
    renderPage();
    expect(await screen.findByText("Pair a device")).toBeInTheDocument();
    expect(screen.getByText(/phone app/)).toBeInTheDocument();
    fireEvent.click(screen.getByRole("button", { name: "Generate pairing code" }));
    expect(await screen.findByRole("img", { name: "Pairing QR code" })).toBeInTheDocument();
    expect(screen.getByText(window.location.origin)).toBeInTheDocument();
  });
});
