import * as SecureStore from "expo-secure-store";

const ORIGIN = "fb.origin";
const TOKEN = "fb.token";

export type Session = { origin: string; token: string };

export async function loadSession(): Promise<Session | null> {
  const [origin, token] = await Promise.all([
    SecureStore.getItemAsync(ORIGIN),
    SecureStore.getItemAsync(TOKEN),
  ]);
  return origin && token ? { origin, token } : null;
}

export async function saveSession(s: Session): Promise<void> {
  await SecureStore.setItemAsync(ORIGIN, s.origin);
  await SecureStore.setItemAsync(TOKEN, s.token);
}

export async function clearSession(): Promise<void> {
  await SecureStore.deleteItemAsync(ORIGIN);
  await SecureStore.deleteItemAsync(TOKEN);
}
