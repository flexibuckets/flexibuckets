import { afterEach, beforeEach, expect, it, vi } from "vitest";
import { ApiError, api, setUnauthorizedHandler } from "./client";
import { login, me } from "./auth";

const fetchMock = vi.fn();

function json(status: number, body: unknown) {
  return new Response(JSON.stringify(body), {
    status,
    headers: { "Content-Type": "application/json" },
  });
}

beforeEach(() => {
  fetchMock.mockReset();
  vi.stubGlobal("fetch", fetchMock);
  setUnauthorizedHandler(() => {});
});
afterEach(() => vi.unstubAllGlobals());

it("sends JSON with same-origin credentials", async () => {
  fetchMock.mockResolvedValue(json(200, { ok: true }));
  const input = { a: 1 };
  await api("/things", { method: "POST", body: input });
  const [url, init] = fetchMock.mock.calls[0];
  expect(url).toBe("/api/v2/things");
  expect(init.method).toBe("POST");
  expect(init.headers["Content-Type"]).toBe("application/json");
  expect(init.credentials).toBe("same-origin");
  expect(init.body).toBe(JSON.stringify(input));
});

it("GET sends no body and no content-type", async () => {
  fetchMock.mockResolvedValue(json(200, {}));
  await api("/things");
  const [, init] = fetchMock.mock.calls[0];
  expect(init.method).toBe("GET");
  expect(init.body).toBeUndefined();
  expect(init.headers["Content-Type"]).toBeUndefined();
});

it("throws ApiError with server message and code", async () => {
  fetchMock.mockResolvedValue(json(400, { error: "bad", code: "invalid_token" }));
  const err = await api("/x").catch((e) => e);
  expect(err).toBeInstanceOf(ApiError);
  expect(err).toMatchObject({ status: 400, message: "bad", code: "invalid_token" });
});

it("falls back to a generic message for non-JSON errors", async () => {
  fetchMock.mockResolvedValue(
    new Response("<html></html>", { status: 502, headers: { "Content-Type": "text/html" } }),
  );
  const err = (await api("/x").catch((e) => e)) as ApiError;
  expect(err).toBeInstanceOf(ApiError);
  expect(err.message).toBe("Something went wrong (502)");
  expect(err.status).toBe(502);
});

it("204 resolves undefined", async () => {
  fetchMock.mockResolvedValue(new Response(null, { status: 204 }));
  await expect(api("/x", { method: "POST" })).resolves.toBeUndefined();
});

it("401 calls the unauthorized handler once and rejects", async () => {
  const handler = vi.fn();
  setUnauthorizedHandler(handler);
  fetchMock.mockResolvedValue(json(401, { error: "Unauthorized" }));
  await expect(api("/buckets")).rejects.toMatchObject({ status: 401 });
  expect(handler).toHaveBeenCalledTimes(1);
});

it("me() returns null on 401 without calling the handler", async () => {
  const handler = vi.fn();
  setUnauthorizedHandler(handler);
  fetchMock.mockResolvedValue(json(401, { error: "Unauthorized" }));
  await expect(me()).resolves.toBeNull();
  expect(handler).not.toHaveBeenCalled();
});

it("login() 401 does not call the handler", async () => {
  const handler = vi.fn();
  setUnauthorizedHandler(handler);
  fetchMock.mockResolvedValue(json(401, { error: "Wrong email or password" }));
  await expect(login("a@b.c", "x")).rejects.toMatchObject({
    status: 401,
    message: "Wrong email or password",
  });
  expect(handler).not.toHaveBeenCalled();
});
