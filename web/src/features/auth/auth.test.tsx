import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { RouterProvider, createMemoryHistory } from "@tanstack/react-router";
import { cleanup, render, screen, waitFor } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { toast } from "sonner";

import { createAppRouter } from "@/routes";

vi.mock("sonner", () => ({ toast: { success: vi.fn(), error: vi.fn() }, Toaster: () => null }));

type Mock = {
  needsSetup?: boolean;
  signupsAllowed?: boolean;
  passwordReset?: boolean;
  loginError?: { status: number; body: unknown };
  resetError?: { status: number; body: unknown };
  networkDown?: boolean;
  forgotStatus?: number;
  slowRegister?: boolean;
  setupRefetchFails?: boolean;
};

const alice = { id: "u1", email: "alice@example.com", name: "Alice", isAdmin: true };
const json = (status: number, body: unknown) =>
  new Response(JSON.stringify(body), { status, headers: { "Content-Type": "application/json" } });

function mockApi(m: Mock = {}) {
  const calls: string[] = [];
  let signedIn = false;
  let needsSetup = !!m.needsSetup;
  vi.stubGlobal(
    "fetch",
    vi.fn(async (input: RequestInfo | URL, init?: RequestInit) => {
      const path = String(input).replace("/api/v2", "");
      calls.push(`${init?.method ?? "GET"} ${path}`);
      switch (path) {
        case "/auth/setup":
          if (m.setupRefetchFails && signedIn) return json(500, { error: "boom" });
          return json(200, { needsSetup, signupsAllowed: m.signupsAllowed ?? true, passwordReset: m.passwordReset ?? true });
        case "/auth/me":
          return signedIn ? json(200, { user: alice }) : json(401, { error: "Not signed in" });
        case "/auth/register":
          if (m.networkDown) throw new TypeError("Failed to fetch");
          if (m.slowRegister) await new Promise((r) => setTimeout(r, 50));
          signedIn = true;
          needsSetup = false;
          return json(200, { user: alice });
        case "/auth/login":
          if (m.loginError) return json(m.loginError.status, m.loginError.body);
          signedIn = true;
          return json(200, { user: alice });
        case "/auth/password/forgot":
          if (m.forgotStatus && m.forgotStatus !== 202) return json(m.forgotStatus, { error: `server said ${m.forgotStatus}` });
          return new Response(null, { status: 204 });
        case "/auth/password/reset":
          if (m.resetError) return json(m.resetError.status, m.resetError.body);
          return new Response(null, { status: 204 });
        case "/buckets":
          return json(200, { buckets: [] });
        case "/stats":
          return json(200, { stats: { bytes: 0, files: 0, perBucket: [] } });
        default:
          return json(404, { error: "nope" });
      }
    }),
  );
  return calls;
}

function open(path: string) {
  const queryClient = new QueryClient({ defaultOptions: { queries: { retry: false } } });
  const router = createAppRouter(queryClient, createMemoryHistory({ initialEntries: [path] }));
  render(
    <QueryClientProvider client={queryClient}>
      <RouterProvider router={router} />
    </QueryClientProvider>,
  );
  return router;
}

afterEach(() => {
  vi.unstubAllGlobals();
  vi.clearAllMocks();
});

describe("auth screens", () => {
  it("setup creates the admin and lands on /", async () => {
    const calls = mockApi({ needsSetup: true });
    const router = open("/setup");
    const user = userEvent.setup();
    await user.type(await screen.findByLabelText("Name"), "Alice");
    await user.type(screen.getByLabelText("Email"), "alice@example.com");
    await user.type(screen.getByLabelText("Password"), "correct horse");
    await user.click(screen.getByRole("button", { name: "Create admin account" }));
    await waitFor(() => expect(router.state.location.pathname).toBe("/"));
    expect(await screen.findByRole("heading", { name: "Your files" })).toBeInTheDocument();
    expect(calls).toContain("POST /auth/register");
  });

  it("sign in shows the server's 'Invalid email or password' and stays", async () => {
    mockApi({ loginError: { status: 401, body: { error: "Invalid email or password" } } });
    const router = open("/signin");
    const user = userEvent.setup();
    await user.type(await screen.findByLabelText("Email"), "a@b.co");
    await user.type(screen.getByLabelText("Password"), "wrongpassword");
    await user.click(screen.getByRole("button", { name: "Sign in" }));
    expect(await screen.findByRole("alert")).toHaveTextContent("Invalid email or password");
    expect(router.state.location.pathname).toBe("/signin");
  });

  it("sign in follows a safe next and ignores //evil.com", async () => {
    mockApi();
    const router = open("/signin?next=%2Fb%2Fx");
    const user = userEvent.setup();
    await user.type(await screen.findByLabelText("Email"), "a@b.co");
    await user.type(screen.getByLabelText("Password"), "correct horse");
    await user.click(screen.getByRole("button", { name: "Sign in" }));
    await waitFor(() => expect(router.state.location.pathname).toBe("/b/x"));
  });

  it("sign in ignores an unsafe next", async () => {
    mockApi();
    const router = open("/signin?next=%2F%2Fevil.com");
    const user = userEvent.setup();
    await user.type(await screen.findByLabelText("Email"), "a@b.co");
    await user.type(screen.getByLabelText("Password"), "correct horse");
    await user.click(screen.getByRole("button", { name: "Sign in" }));
    await waitFor(() => expect(router.state.location.pathname).toBe("/"));
    expect(router.state.location.href).not.toContain("evil");
  });

  it("sign in shows the links only when the server allows them", async () => {
    mockApi({ signupsAllowed: false, passwordReset: true });
    open("/signin");
    expect(await screen.findByRole("link", { name: "Forgot password?" })).toBeInTheDocument();
    expect(screen.queryByRole("link", { name: "Create an account" })).not.toBeInTheDocument();
  });

  it("sign in shows an ask-your-admin line when password reset is off", async () => {
    mockApi({ passwordReset: false });
    open("/signin");
    expect(await screen.findByText("Forgot your password? Ask your admin.")).toBeInTheDocument();
    expect(screen.queryByRole("link", { name: "Forgot password?" })).not.toBeInTheDocument();
  });

  it("forgot-password explains reset is unavailable and shows no form when password reset is off", async () => {
    mockApi({ passwordReset: false });
    open("/forgot-password");
    expect(
      await screen.findByText("Password reset by email isn't set up on this server. Ask your admin."),
    ).toBeInTheDocument();
    expect(screen.queryByLabelText("Email")).not.toBeInTheDocument();
    expect(screen.queryByRole("button", { name: "Send reset link" })).not.toBeInTheDocument();
    expect(screen.getByRole("link", { name: "Back to sign in" })).toHaveAttribute("href", "/signin");
  });

  it("register shows the sign-ups-off message when signupsAllowed is false", async () => {
    mockApi({ signupsAllowed: false });
    open("/register");
    expect(
      await screen.findByText("Sign-ups are turned off on this server. Ask the admin for an account."),
    ).toBeInTheDocument();
    expect(screen.queryByRole("button", { name: "Create account" })).not.toBeInTheDocument();
  });

  it("forgot shows the same confirmation for any email", async () => {
    mockApi();
    open("/forgot-password");
    const user = userEvent.setup();
    await user.type(await screen.findByLabelText("Email"), "nobody@example.com");
    await user.click(screen.getByRole("button", { name: "Send reset link" }));
    expect(
      await screen.findByText("If an account exists for that email, a reset link is on its way."),
    ).toBeInTheDocument();
  });

  it("reset without token shows 'This reset link is incomplete' and never calls the API", async () => {
    const calls = mockApi();
    open("/reset-password");
    expect(await screen.findByText("This reset link is incomplete")).toBeInTheDocument();
    expect(screen.getByRole("link", { name: "Request a new link" })).toHaveAttribute("href", "/forgot-password");
    expect(calls.filter((c) => c.includes("/password/"))).toEqual([]);
  });

  it("reset with invalid_token shows the server message and a link to /forgot-password", async () => {
    mockApi({ resetError: { status: 400, body: { error: "This reset link has expired", code: "invalid_token" } } });
    open("/reset-password#token=abc");
    const user = userEvent.setup();
    await user.type(await screen.findByLabelText("New password"), "correct horse");
    await user.type(screen.getByLabelText("Confirm password"), "correct horse");
    await user.click(screen.getByRole("button", { name: "Change password" }));
    expect(await screen.findByRole("alert")).toHaveTextContent("This reset link has expired");
    expect(screen.getByRole("link", { name: "Request a new link" })).toHaveAttribute("href", "/forgot-password");
  });

  it("reset success toasts and goes to /signin, and the hash is cleared", async () => {
    const calls = mockApi();
    window.history.replaceState(null, "", "/reset-password#token=abc");
    const router = open("/reset-password#token=abc");
    const user = userEvent.setup();
    await user.type(await screen.findByLabelText("New password"), "correct horse");
    await user.type(screen.getByLabelText("Confirm password"), "correct horse");
    expect(window.location.hash).toBe("");
    await user.click(screen.getByRole("button", { name: "Change password" }));
    await waitFor(() => expect(router.state.location.pathname).toBe("/signin"));
    expect(toast.success).toHaveBeenCalledWith("Password changed. Sign in with your new password.");
    expect(calls).toContain("POST /auth/password/reset");
  });

  it("password under 8 characters is caught before calling the API", async () => {
    const calls = mockApi({ needsSetup: true });
    open("/setup");
    const user = userEvent.setup();
    await user.type(await screen.findByLabelText("Name"), "Alice");
    await user.type(screen.getByLabelText("Email"), "a@b.co");
    await user.type(screen.getByLabelText("Password"), "short");
    await user.click(screen.getByRole("button", { name: "Create admin account" }));
    expect(await screen.findByText("Use at least 8 characters")).toBeInTheDocument();
    expect(calls).not.toContain("POST /auth/register");
  });

  it("mismatched confirmation is caught before calling the API", async () => {
    const calls = mockApi();
    open("/reset-password#token=abc");
    const user = userEvent.setup();
    await user.type(await screen.findByLabelText("New password"), "correct horse");
    await user.type(screen.getByLabelText("Confirm password"), "different one");
    await user.click(screen.getByRole("button", { name: "Change password" }));
    expect(await screen.findByText("Passwords don't match")).toBeInTheDocument();
    expect(calls.filter((c) => c.includes("/password/"))).toEqual([]);
  });

  it("a network failure shows a friendly message, not 'Failed to fetch'", async () => {
    mockApi({ needsSetup: true, networkDown: true });
    open("/setup");
    const user = userEvent.setup();
    await user.type(await screen.findByLabelText("Name"), "Alice");
    await user.type(screen.getByLabelText("Email"), "a@b.co");
    await user.type(screen.getByLabelText("Password"), "correct horse");
    await user.click(screen.getByRole("button", { name: "Create admin account" }));
    expect(await screen.findByRole("alert")).toHaveTextContent("Can't reach the server. Check your connection.");
  });

  it("a 429 shows the server message as returned", async () => {
    mockApi({ loginError: { status: 429, body: { error: "Too many attempts. Try again in 5 minutes." } } });
    open("/signin");
    const user = userEvent.setup();
    await user.type(await screen.findByLabelText("Email"), "a@b.co");
    await user.type(screen.getByLabelText("Password"), "correct horse");
    await user.click(screen.getByRole("button", { name: "Sign in" }));
    expect(await screen.findByRole("alert")).toHaveTextContent("Too many attempts. Try again in 5 minutes.");
  });

  it("forgot shows the server's 400 for a malformed email, not the confirmation", async () => {
    mockApi({ forgotStatus: 400 });
    open("/forgot-password");
    const user = userEvent.setup();
    await user.type(await screen.findByLabelText("Email"), "foo");
    await user.click(screen.getByRole("button", { name: "Send reset link" }));
    expect(await screen.findByRole("alert")).toHaveTextContent("server said 400");
    expect(screen.queryByText(/reset link is on its way/)).not.toBeInTheDocument();
  });

  it.each([429, 500])("forgot does not claim success on a %i", async (status) => {
    mockApi({ forgotStatus: status });
    open("/forgot-password");
    const user = userEvent.setup();
    await user.type(await screen.findByLabelText("Email"), "a@b.co");
    await user.click(screen.getByRole("button", { name: "Send reset link" }));
    expect(await screen.findByRole("alert")).toHaveTextContent(`server said ${status}`);
    expect(screen.queryByText(/reset link is on its way/)).not.toBeInTheDocument();
  });

  it("forgot shows the confirmation for two different valid emails", async () => {
    mockApi({ forgotStatus: 202 });
    for (const email of ["one@example.com", "two@example.com"]) {
      open("/forgot-password");
      const user = userEvent.setup();
      await user.type(await screen.findByLabelText("Email"), email);
      await user.click(screen.getByRole("button", { name: "Send reset link" }));
      expect(await screen.findByText("If an account exists for that email, a reset link is on its way.")).toBeInTheDocument();
      cleanup();
    }
  });

  it("a second submit while one is pending is ignored", async () => {
    const calls = mockApi({ needsSetup: true, slowRegister: true });
    open("/setup");
    const user = userEvent.setup();
    await user.type(await screen.findByLabelText("Name"), "Alice");
    await user.type(screen.getByLabelText("Email"), "a@b.co");
    await user.type(screen.getByLabelText("Password"), "correct horse");
    const button = screen.getByRole("button", { name: "Create admin account" });
    await user.dblClick(button);
    await screen.findByRole("heading", { name: "Your files" });
    expect(calls.filter((c) => c === "POST /auth/register")).toHaveLength(1);
  });

  it("setup still lands on / when refreshing the setup state fails", async () => {
    mockApi({ needsSetup: true, setupRefetchFails: true });
    const router = open("/setup");
    const user = userEvent.setup();
    await user.type(await screen.findByLabelText("Name"), "Alice");
    await user.type(screen.getByLabelText("Email"), "a@b.co");
    await user.type(screen.getByLabelText("Password"), "correct horse");
    await user.click(screen.getByRole("button", { name: "Create admin account" }));
    await waitFor(() => expect(router.state.location.pathname).toBe("/"));
  });
});
