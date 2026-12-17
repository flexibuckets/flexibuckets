import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { Redirect, Stack, useSegments } from "expo-router";
import { StatusBar } from "expo-status-bar";
import { useColorScheme } from "react-native";
import { useEffect, useState } from "react";
import { SessionProvider, useSession } from "../src/features/session-context";

const PUBLIC_ROUTES = ["connect", "scan", "pair"];

function Gate() {
  const { session, client, ready, guard } = useSession();
  const first = useSegments()[0] as string | undefined;

  // Verify the stored token on start; a revoked token signs the device out.
  useEffect(() => {
    if (!client) return;
    client.me().catch((e) => {
      guard(e);
    });
  }, [client, guard]);

  if (!ready) return null;
  const isPublic = first !== undefined && PUBLIC_ROUTES.includes(first);
  if (!session && !isPublic) return <Redirect href="/connect" />;
  if (session && (first === undefined || isPublic)) return <Redirect href="/buckets" />;
  return <Stack screenOptions={{ headerShown: false }} />;
}

export default function RootLayout() {
  const [queryClient] = useState(() => new QueryClient());
  const dark = useColorScheme() === "dark";
  return (
    <QueryClientProvider client={queryClient}>
      <SessionProvider>
        <StatusBar style={dark ? "light" : "dark"} />
        <Gate />
      </SessionProvider>
    </QueryClientProvider>
  );
}
