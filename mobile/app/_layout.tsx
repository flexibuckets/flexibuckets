import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { Stack } from "expo-router";
import { StatusBar } from "expo-status-bar";
import { useColorScheme } from "react-native";
import { useEffect, useState } from "react";
import { cleanDownloads } from "../src/features/download";
import { SessionProvider, useSession } from "../src/features/session-context";

function Gate() {
  const { session, client, guard } = useSession();

  // Verify the stored token on start; a revoked token signs the device out.
  useEffect(() => {
    if (!client) return;
    client.me().catch((e) => {
      guard(e);
    });
  }, [client, guard]);

  // The Stack is always mounted; routes are gated with Stack.Protected so that
  // cold-start deep links (flexibuckets://pair) are not lost to an early redirect.
  return (
    <Stack screenOptions={{ headerShown: false }}>
      <Stack.Screen name="index" />
      <Stack.Protected guard={!session}>
        <Stack.Screen name="connect" />
        <Stack.Screen name="scan" />
        <Stack.Screen name="pair" />
      </Stack.Protected>
      <Stack.Protected guard={!!session}>
        <Stack.Screen name="buckets" />
        <Stack.Screen name="bucket/[id]" />
        <Stack.Screen name="settings" />
      </Stack.Protected>
    </Stack>
  );
}

export default function RootLayout() {
  const [queryClient] = useState(() => new QueryClient());
  const dark = useColorScheme() === "dark";
  useEffect(() => {
    cleanDownloads();
  }, []);
  return (
    <QueryClientProvider client={queryClient}>
      <SessionProvider>
        <StatusBar style={dark ? "light" : "dark"} />
        <Gate />
      </SessionProvider>
    </QueryClientProvider>
  );
}
