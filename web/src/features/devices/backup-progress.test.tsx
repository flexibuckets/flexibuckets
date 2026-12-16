import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { RouterProvider, createMemoryHistory, createRootRoute, createRoute, createRouter } from "@tanstack/react-router";
import { render, screen } from "@testing-library/react";

import { BackupBanner, BackupProgress, useDeviceProgress, type DeviceProgress } from "./backup-progress";

const json = (body: unknown) => new Response(JSON.stringify(body), { status: 200, headers: { "Content-Type": "application/json" } });

function prog(over: Partial<DeviceProgress> = {}): DeviceProgress {
  return {
    state: "uploading", mappingId: "m1", localPath: "/Users/a/Pictures", bucketId: "b1", prefix: "backup/",
    file: "photos/a.jpg", fileBytes: 10, fileSize: 100, filesDone: 3, filesTotal: 10,
    bytesDone: 500, bytesTotal: 1000, speed: 2048, eta: 41, updatedAt: new Date().toISOString(), ...over,
  };
}
const device = (id: string, name: string, progress: DeviceProgress | null) =>
  ({ id, name, platform: "darwin", userEmail: "", lastSeen: null, revokedAt: null, scope: null, progress });

function mockApi(devices: unknown[]) {
  vi.stubGlobal("fetch", vi.fn(async (input: RequestInfo | URL) => {
    const path = String(input).replace("/api/v2", "");
    if (path === "/devices") return json({ devices });
    if (path === "/buckets") return json({ buckets: [{ id: "b1", name: "Photos bucket" }] });
    return new Response("{}", { status: 404 });
  }));
}

function Card({ id }: { id: string }) {
  const q = useDeviceProgress();
  const d = q.data?.devices.find((x) => x.id === id);
  return d ? <BackupProgress progress={d.progress} /> : null;
}

function renderWith(ui: React.ReactNode) {
  const qc = new QueryClient({ defaultOptions: { queries: { retry: false } } });
  const root = createRootRoute({ component: () => ui });
  const dev = createRoute({ getParentRoute: () => root, path: "/settings/$section", component: () => null });
  const router = createRouter({ routeTree: root.addChildren([dev]), history: createMemoryHistory({ initialEntries: ["/"] }) });
  return render(<QueryClientProvider client={qc}><RouterProvider router={router} /></QueryClientProvider>);
}

afterEach(() => vi.unstubAllGlobals());

describe("BackupProgress", () => {
  it("shows an uploading device", async () => {
    mockApi([device("d1", "MacBook", prog())]);
    renderWith(<Card id="d1" />);
    expect(await screen.findByText("/Users/a/Pictures → Photos bucket/backup/")).toBeInTheDocument();
    expect(screen.getByRole("progressbar")).toHaveAttribute("aria-valuenow", "50");
    expect(screen.getByText(/3 of 10 files · 500 B of 1000 B · 2\.0 KB\/s · 0:41 left/)).toBeInTheDocument();
    const now = screen.getByText("Now: photos/a.jpg");
    expect(now).toHaveAttribute("title", "photos/a.jpg");
  });

  it("shows an idle device", async () => {
    mockApi([device("d1", "MacBook", prog({ state: "idle", filesDone: 12 }))]);
    renderWith(<Card id="d1" />);
    expect(await screen.findByText("Up to date · 12 files backed up in the last run")).toBeInTheDocument();
  });

  it("says Not reporting for a stale upload", async () => {
    mockApi([device("d1", "MacBook", prog({ stale: true }))]);
    renderWith(<Card id="d1" />);
    expect(await screen.findByText(/Not reporting/)).toBeInTheDocument();
    expect(screen.queryByRole("progressbar")).toBeNull();
  });
});

describe("BackupBanner", () => {
  it("is hidden when nothing is active", async () => {
    mockApi([device("d1", "MacBook", prog({ state: "idle" })), device("d2", "Old", prog({ stale: true }))]);
    renderWith(<BackupBanner />);
    await new Promise((r) => setTimeout(r, 50));
    expect(screen.queryByText(/Backing up/)).toBeNull();
  });

  it("names the one active device and links to the devices page", async () => {
    mockApi([device("d1", "MacBook", prog({ eta: null }))]);
    renderWith(<BackupBanner />);
    const link = await screen.findByRole("link", { name: /Backing up from MacBook · 50%/ });
    expect(link).toHaveAttribute("href", "/settings/devices");
    expect(link.closest("[aria-live]")).toHaveAttribute("aria-live", "polite");
  });

  it("counts devices when several are active", async () => {
    mockApi([device("d1", "MacBook", prog()), device("d2", "Desktop", prog({ state: "scanning", bytesDone: 0, bytesTotal: 1000 }))]);
    renderWith(<BackupBanner />);
    expect(await screen.findByText(/Backing up from 2 devices · 25%/)).toBeInTheDocument();
  });
});
