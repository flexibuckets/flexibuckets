import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { render, screen, waitFor } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { ShareDialog } from "./share";

const json = (body: unknown, status = 200) => new Response(JSON.stringify(body), {
  status, headers: { "Content-Type": "application/json" },
});

afterEach(() => vi.unstubAllGlobals());

it("creates a share and stops sharing", async () => {
  const share = { token: "abc", url: "https://files.test/s/abc", kind: "file", itemId: "f", name: "Report" };
  const fetcher = vi.fn(async (_input: RequestInfo | URL, init?: RequestInit) => {
    if (init?.method === "PUT") return json({ share });
    if (init?.method === "DELETE") return new Response(null, { status: 204 });
    return json({ error: "Not found" }, 404);
  });
  vi.stubGlobal("fetch", fetcher);
  const client = new QueryClient({ defaultOptions: { queries: { retry: false } } });
  render(<QueryClientProvider client={client}><ShareDialog kind="file" id="f" name="Report" close={() => {}} /></QueryClientProvider>);
  await userEvent.click(await screen.findByRole("button", { name: "Create link" }));
  expect(await screen.findByDisplayValue(share.url)).toBeInTheDocument();
  await userEvent.click(screen.getByRole("button", { name: "Stop sharing" }));
  await waitFor(() => expect(screen.getByRole("button", { name: "Create link" })).toBeInTheDocument());
  expect(fetcher.mock.calls.map(([, init]) => init?.method)).toEqual(["GET", "PUT", "DELETE"]);
});
