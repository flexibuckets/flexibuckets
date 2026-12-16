import { ApiError, api } from "./client";

export type User = {
  id: string;
  email: string;
  name?: string;
  image?: string;
  isAdmin: boolean;
};

export type SetupState = {
  needsSetup: boolean;
  signupsAllowed: boolean;
  passwordReset: boolean;
};

const skip = { skipUnauthorized: true };

export const getSetup = () => api<SetupState>("/auth/setup");

export async function me(): Promise<User | null> {
  try {
    return (await api<{ user: User }>("/auth/me", {}, skip)).user;
  } catch (e) {
    if (e instanceof ApiError && e.status === 401) return null;
    throw e;
  }
}

export async function login(email: string, password: string): Promise<User> {
  return (await api<{ user: User }>("/auth/login", { method: "POST", body: { email, password } }, skip)).user;
}

/** The first user to register becomes admin, which is how setup works. */
export async function register(email: string, password: string, name: string): Promise<User> {
  return (await api<{ user: User }>("/auth/register", { method: "POST", body: { email, password, name } })).user;
}

export const logout = () => api<void>("/auth/logout", { method: "POST" }, skip);

export const forgotPassword = (email: string) =>
  api<void>("/auth/password/forgot", { method: "POST", body: { email } });

export const resetPassword = (token: string, password: string) =>
  api<void>("/auth/password/reset", { method: "POST", body: { token, password } });
