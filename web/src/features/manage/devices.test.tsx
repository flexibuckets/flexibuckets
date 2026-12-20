import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { fireEvent, render, screen, waitFor } from "@testing-library/react";

import { DevicesPage } from "./devices";
import { pairLink } from "./pair-link";

const json = (body: unknown) => new Response(JSON.stringify(body), { status: 200, headers: { "Content-Type": "application/json" } });

const device = (over: Record<string, unknown> = {}) =>
  ({ id: "d1", name: "Pixel", platform: "android", userId: "u1", userEmail: "a@x.io", lastSeen: null, revokedAt: null, scope: null, progress: null, canRead: false, ...over });

function mockApi(devices: unknown[], pairing: Record<string, unknown> = { code: "abc" }) {
  const fetchMock = vi.fn(async (input: RequestInfo | URL, init?: RequestInit) => {
    const path = String(input).replace("/api/v2", "");
    if (path === "/auth/me") return json({ user: { id: "u1", email: "a@x.io", isAdmin: false } });
    if (path === "/devices") return json({ devices });
    if (path === "/devices/policies") return json({ policies: [] });
    if (path === "/devices/pairings" && init?.method === "POST") return json(pairing);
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
  it("toggles full app access for an owned device", async () => {
    const fetchMock = mockApi([device()]);
    renderPage();
    const box = await screen.findByRole("checkbox", { name: /Full app access for Pixel/ });
    expect(box).not.toBeChecked();
    fireEvent.click(box);
    await waitFor(() => {
      const call = fetchMock.mock.calls.find(([u, i]) => String(u).endsWith("/devices/d1/read") && i?.method === "PATCH");
      expect(call).toBeTruthy();
      expect(JSON.parse(String(call![1]!.body))).toEqual({ canRead: true });
    });
  });

  it("shows the server's public address with the QR code", async () => {
    mockApi([], { code: "abc", server: "https://files.example.com" });
    renderPage();
    fireEvent.click(await screen.findByRole("button", { name: "Generate pairing code" }));
    expect(await screen.findByRole("img", { name: "Pairing QR code" })).toBeInTheDocument();
    expect(screen.getByText("https://files.example.com")).toBeInTheDocument();
    expect(screen.queryByText(window.location.origin)).not.toBeInTheDocument();
  });

  it("falls back to this page's address when the server sends none", async () => {
    mockApi([]);
    renderPage();
    expect(await screen.findByText("Pair a device")).toBeInTheDocument();
    expect(screen.getByText(/phone app/)).toBeInTheDocument();
    fireEvent.click(screen.getByRole("button", { name: "Generate pairing code" }));
    expect(await screen.findByRole("img", { name: "Pairing QR code" })).toBeInTheDocument();
    expect(screen.getByText(window.location.origin)).toBeInTheDocument();
  });

  it("asks for full app access before generating, on by default", async () => {
    const fetchMock = mockApi([]);
    renderPage();
    const box = await screen.findByRole("checkbox", { name: /Full app access/ });
    expect(box).toBeChecked();
    fireEvent.click(screen.getByRole("button", { name: "Generate pairing code" }));
    await screen.findByRole("img", { name: "Pairing QR code" });
    const pairing = () => fetchMock.mock.calls.filter(([u, i]) => String(u).endsWith("/devices/pairings") && i?.method === "POST");
    expect(JSON.parse(String(pairing()[0][1]!.body))).toEqual({ canRead: true });
    fireEvent.click(box);
    fireEvent.click(screen.getByRole("button", { name: "Generate pairing code" }));
    await waitFor(() => expect(pairing()).toHaveLength(2));
    expect(JSON.parse(String(pairing()[1][1]!.body))).toEqual({ canRead: false });
  });
});
