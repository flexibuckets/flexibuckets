import { isRevoked } from "../api/client";

/**
 * Revokes this device on the server. Returns "revoked" when the server confirmed
 * (or the token was already revoked), or "unreachable" when it could not be told.
 */
export async function revokeOnServer(forget: () => Promise<unknown>): Promise<"revoked" | "unreachable"> {
  try {
    await forget();
    return "revoked";
  } catch (e) {
    return isRevoked(e) ? "revoked" : "unreachable";
  }
}
