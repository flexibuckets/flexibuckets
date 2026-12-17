import { act, renderHook, waitFor } from "@testing-library/react-native";
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import type { ReactNode } from "react";
import { ApiError, REVOKED } from "../src/api/client";
import { SessionProvider, useSession } from "../src/features/session-context";

const mockStore = new Map<string, string>();
jest.mock("expo-secure-store", () => ({
  getItemAsync: jest.fn(async (k: string) => mockStore.get(k) ?? null),
  setItemAsync: jest.fn(async (k: string, v: string) => {
    mockStore.set(k, v);
  }),
  deleteItemAsync: jest.fn(async (k: string) => {
    mockStore.delete(k);
  }),
}));

const queryClient = new QueryClient();
const wrapper = ({ children }: { children: ReactNode }) => (
  <QueryClientProvider client={queryClient}>
    <SessionProvider>{children}</SessionProvider>
  </QueryClientProvider>
);

async function setup() {
  const hook = await renderHook(() => useSession(), { wrapper });
  await waitFor(() => expect(hook.result.current.ready).toBe(true));
  return hook;
}

describe("session context", () => {
  beforeEach(() => {
    mockStore.clear();
    queryClient.clear();
  });

  it("signIn saves both keys", async () => {
    const { result } = await setup();
    await act(() => result.current.signIn("https://x.test", "tok"));
    expect(mockStore.get("fb.origin")).toBe("https://x.test");
    expect(mockStore.get("fb.token")).toBe("tok");
    expect(result.current.session).toEqual({ origin: "https://x.test", token: "tok" });
    expect(result.current.client).not.toBeNull();
  });

  it("guard on a revoked token signs out with a notice", async () => {
    const { result } = await setup();
    await act(() => result.current.signIn("https://x.test", "tok"));
    let handled = false;
    await act(async () => {
      handled = result.current.guard(new ApiError(401, REVOKED));
    });
    expect(handled).toBe(true);
    await waitFor(() => expect(result.current.session).toBeNull());
    expect(mockStore.size).toBe(0);
    expect(result.current.notice).toBe("This device was disconnected");
  });

  it("guard ignores any other 401", async () => {
    const { result } = await setup();
    await act(() => result.current.signIn("https://x.test", "tok"));
    let handled = true;
    await act(async () => {
      handled = result.current.guard(new ApiError(401, "Unauthorized"));
    });
    expect(handled).toBe(false);
    expect(mockStore.get("fb.token")).toBe("tok");
    expect(result.current.session).not.toBeNull();
  });

  it("clears cached queries on sign-in and sign-out", async () => {
    const { result } = await setup();
    queryClient.setQueryData(["buckets"], ["old"]);
    await act(() => result.current.signIn("https://x.test", "tok"));
    expect(queryClient.getQueryData(["buckets"])).toBeUndefined();
    queryClient.setQueryData(["buckets"], ["old"]);
    await act(() => result.current.signOut());
    expect(queryClient.getQueryData(["buckets"])).toBeUndefined();
  });
});
