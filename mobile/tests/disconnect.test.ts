import { ApiError, REVOKED } from "../src/api/client";
import { revokeOnServer } from "../src/features/disconnect";

describe("revokeOnServer", () => {
  it("is revoked when forget succeeds", async () => {
    expect(await revokeOnServer(async () => {})).toBe("revoked");
  });
  it("treats an already revoked token as revoked", async () => {
    expect(await revokeOnServer(async () => { throw new ApiError(401, REVOKED); })).toBe("revoked");
  });
  it("is unreachable on a network or server failure", async () => {
    expect(await revokeOnServer(async () => { throw new TypeError("Network request failed"); })).toBe("unreachable");
    expect(await revokeOnServer(async () => { throw new ApiError(500, "boom"); })).toBe("unreachable");
  });
});
