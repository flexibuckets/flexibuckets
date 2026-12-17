import { useQueryClient } from "@tanstack/react-query";
import { createContext, useCallback, useContext, useEffect, useMemo, useState, type ReactNode } from "react";
import { createClient, isRevoked, type Client } from "../api/client";
import { clearSession, loadSession, saveSession, type Session } from "../session";

export const DISCONNECTED = "This device was disconnected";

type SessionValue = {
  session: Session | null;
  client: Client | null;
  /** False until the stored session has been read from secure storage. */
  ready: boolean;
  signIn(origin: string, token: string): Promise<void>;
  signOut(message?: string): Promise<void>;
  /** Signs out and returns true when e is the server's "token revoked" answer. */
  guard(e: unknown): boolean;
  notice: string | null;
  clearNotice(): void;
};

const Ctx = createContext<SessionValue | null>(null);

export function SessionProvider({ children }: { children: ReactNode }) {
  const queryClient = useQueryClient();
  const [session, setSession] = useState<Session | null>(null);
  const [ready, setReady] = useState(false);
  const [notice, setNotice] = useState<string | null>(null);

  useEffect(() => {
    let alive = true;
    loadSession()
      .then((s) => alive && setSession(s))
      .catch(() => {})
      .finally(() => alive && setReady(true));
    return () => {
      alive = false;
    };
  }, []);

  const signIn = useCallback(async (origin: string, token: string) => {
    await saveSession({ origin, token });
    // Cached data belongs to the previous server or account.
    queryClient.clear();
    setNotice(null);
    setSession({ origin, token });
  }, [queryClient]);

  const signOut = useCallback(async (message?: string) => {
    await clearSession();
    queryClient.clear();
    setSession(null);
    setNotice(message ?? null);
  }, [queryClient]);

  const guard = useCallback(
    (e: unknown) => {
      if (!isRevoked(e)) return false;
      void signOut(DISCONNECTED);
      return true;
    },
    [signOut],
  );

  const client = useMemo(() => (session ? createClient(session.origin, session.token) : null), [session]);
  const clearNotice = useCallback(() => setNotice(null), []);

  const value = useMemo(
    () => ({ session, client, ready, signIn, signOut, guard, notice, clearNotice }),
    [session, client, ready, signIn, signOut, guard, notice, clearNotice],
  );
  return <Ctx.Provider value={value}>{children}</Ctx.Provider>;
}

export function useSession(): SessionValue {
  const v = useContext(Ctx);
  if (!v) throw new Error("useSession must be used inside SessionProvider");
  return v;
}
