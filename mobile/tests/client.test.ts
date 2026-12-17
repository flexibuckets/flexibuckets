import { ApiError, REVOKED, createClient, isRevoked } from "../src/api/client";

const reply = (status: number, body: unknown) =>
  Promise.resolve(new Response(JSON.stringify(body), { status, headers: { "Content-Type": "application/json" } }));

describe("api client", () => {
  it("sends the bearer token", async () => {
    const f = jest.fn(() => reply(200, { buckets: [] }));
    await createClient("https://x.test", "tok", f as unknown as typeof fetch).buckets();
    const [url, init] = f.mock.calls[0] as unknown as [string, RequestInit];
    expect(url).toBe("https://x.test/api/v2/device/browse/buckets");
    expect((init.headers as Record<string, string>).Authorization).toBe("Bearer tok");
  });
  it("builds the list url", async () => {
    const f = jest.fn(() => reply(200, { files: [], folders: [] }));
    await createClient("https://x.test", "t", f as unknown as typeof fetch).list("b1", "f1", "c");
    expect((f.mock.calls[0] as unknown as [string])[0]).toBe(
      "https://x.test/api/v2/device/browse/buckets/b1?folder=f1&cursor=c",
    );
  });
  it("throws ApiError with status and message", async () => {
    const f = jest.fn(() => reply(403, { error: "No read grant" }));
    const err = await createClient("https://x.test", "t", f as unknown as typeof fetch).me().catch((e) => e);
    expect(err).toBeInstanceOf(ApiError);
    expect(err.status).toBe(403);
    expect(err.message).toBe("No read grant");
  });
  it("isRevoked only for the exact revoked 401", () => {
    expect(isRevoked(new ApiError(401, REVOKED))).toBe(true);
    expect(isRevoked(new ApiError(403, REVOKED))).toBe(false);
  });
  it("other 401 keeps token", () => {
    expect(isRevoked(new ApiError(401, "Unauthorized"))).toBe(false);
    expect(isRevoked(new Error(REVOKED))).toBe(false);
  });
  it("pair always sends platform android", async () => {
    const f = jest.fn(() => reply(201, { id: "d", token: "t", userId: "u" }));
    await createClient("https://x.test", undefined, f as unknown as typeof fetch).pair("code", "Pixel");
    const init = (f.mock.calls[0] as unknown as [string, RequestInit])[1];
    expect(JSON.parse(init.body as string)).toEqual({ code: "code", name: "Pixel", platform: "android" });
  });
});
