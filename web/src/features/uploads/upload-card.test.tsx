import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { render, screen } from "@testing-library/react";
import userEvent from "@testing-library/user-event";

import type { Bucket } from "@/api/buckets";
import type { UploadJob } from "./engine";

let jobs: UploadJob[] = [];
const engine = vi.hoisted(() => ({ pause: vi.fn(), resume: vi.fn(), cancel: vi.fn(), retry: vi.fn(), reattach: vi.fn() }));
vi.mock("./store", () => ({ uploadEngine: engine, useUploads: () => jobs }));

import { UploadCard } from "./upload-card";

const json = (body: unknown) =>
  new Response(JSON.stringify(body), { status: 200, headers: { "Content-Type": "application/json" } });

function bucket(role: "owner" | "team", provider?: Bucket["provider"]): Bucket {
  return {
    id: "b1",
    name: "photos",
    bucket: "photos",
    endpoint: "e",
    region: "auto",
    accessKeyHint: "x",
    access: { role, permission: "FULL_ACCESS" },
    provider,
    team: null,
    createdAt: "",
    updatedAt: "",
  } as Bucket;
}

function job(over: Partial<UploadJob>): UploadJob {
  return { id: "j1", name: "a.mp4", size: 100, bucketId: "b1", folderId: null, status: "uploading", loaded: 0, speed: 0, eta: null, ...over };
}

function setup(role: "owner" | "team", provider?: Bucket["provider"]) {
  const calls: string[] = [];
  vi.stubGlobal(
    "fetch",
    vi.fn(async (url: string, init?: RequestInit) => {
      calls.push(`${init?.method ?? "GET"} ${url}`);
      if (url.endsWith("/buckets")) return json({ buckets: [bucket(role, provider)] });
      return json({ applied: true });
    }),
  );
  render(
    <QueryClientProvider client={new QueryClient()}>
      <UploadCard />
    </QueryClientProvider>,
  );
  return calls;
}

afterEach(() => {
  vi.unstubAllGlobals();
  vi.clearAllMocks();
});

describe("UploadCard", () => {
  it("shows progress, speed and time left in mono text", async () => {
    jobs = [job({ size: 100 * 1024 * 1024, loaded: 64 * 1024 * 1024, speed: 18 * 1024 * 1024, eta: 41 })];
    setup("owner");
    expect(await screen.findByText("64% · 18.0 MB/s · 0:41 left")).toBeInTheDocument();
    expect(screen.getByText("Uploading 1 file")).toBeInTheDocument();
  });

  it("offers Allow uploads to the bucket owner, which applies CORS then retries", async () => {
    jobs = [job({ status: "error", error: { code: "cors", message: "x" } })];
    const calls = setup("owner");
    expect(await screen.findByText("This bucket doesn't allow uploads from this address.")).toBeInTheDocument();
    await userEvent.click(await screen.findByRole("button", { name: "Allow uploads" }));
    await vi.waitFor(() => expect(engine.retry).toHaveBeenCalledWith("j1"));
    expect(calls).toContain("POST /api/v2/buckets/b1/cors");
  });

  it("tells team members to ask the owner and shows no button", async () => {
    jobs = [job({ status: "error", error: { code: "cors", message: "x" } })];
    setup("team");
    expect(await screen.findByText("Ask the bucket owner to allow uploads from this address.")).toBeInTheDocument();
    expect(screen.queryByRole("button", { name: "Allow uploads" })).toBeNull();
  });

  it("shows manual CORS steps instead of Allow uploads for providers without a CORS API", async () => {
    jobs = [job({ status: "error", error: { code: "cors", message: "x" } })];
    setup("owner", "BACKBLAZE");
    expect(await screen.findByText("This bucket doesn't allow uploads from this address.")).toBeInTheDocument();
    expect(await screen.findByText(/CORS Rules/)).toBeInTheDocument();
    expect(screen.queryByRole("button", { name: "Allow uploads" })).toBeNull();
  });

  it("asks for the file again on a waiting-file row", async () => {
    jobs = [job({ status: "waiting-file" })];
    setup("owner");
    expect(await screen.findByText("Choose this file again to finish uploading")).toBeInTheDocument();
    expect(screen.getByRole("button", { name: "Choose file" })).toBeInTheDocument();
  });

  it("says Uploads done when everything finished, and clears finished jobs", async () => {
    jobs = [job({ status: "done", loaded: 100 })];
    setup("owner");
    expect(await screen.findByText("Uploads done")).toBeInTheDocument();
    await userEvent.click(screen.getByRole("button", { name: "Clear finished" }));
    expect(engine.cancel).toHaveBeenCalledWith("j1");
  });

  it("renders nothing when there are no jobs", () => {
    jobs = [];
    setup("owner");
    expect(screen.queryByText(/Upload/)).toBeNull();
  });
});
