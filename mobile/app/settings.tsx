import { useQuery } from "@tanstack/react-query";
import { Stack, useRouter } from "expo-router";
import { useEffect } from "react";
import { ActivityIndicator, Alert, Pressable, Text, View } from "react-native";
import { useSafeAreaInsets } from "react-native-safe-area-context";
import { revokeOnServer } from "../src/features/disconnect";
import { QueryError } from "../src/features/query-error";
import { useSession } from "../src/features/session-context";
import { useTheme } from "../src/features/use-theme";

export default function Settings() {
  const t = useTheme();
  const router = useRouter();
  const insets = useSafeAreaInsets();
  const { session, client, guard, signOut } = useSession();
  const q = useQuery({ queryKey: ["me"], queryFn: () => client!.me(), enabled: !!client, retry: false });

  useEffect(() => {
    if (q.error) guard(q.error);
  }, [q.error, guard]);

  function disconnect() {
    Alert.alert("Disconnect this device?", "You will need a new pairing code to connect again.", [
      { text: "Cancel", style: "cancel" },
      {
        text: "Disconnect",
        style: "destructive",
        onPress: async () => {
          const result = await revokeOnServer(() => client!.forget());
          if (result === "revoked") {
            await signOut();
            return;
          }
          Alert.alert(
            "Couldn't reach the server",
            "This phone's access is still active on the server. Revoke the phone from Settings → Devices on the web.",
            [
              { text: "Cancel", style: "cancel" },
              { text: "Disconnect anyway", style: "destructive", onPress: () => void signOut() },
            ],
          );
        },
      },
    ]);
  }

  const row = (label: string, value: string) => (
    <View style={{ paddingVertical: 10 }}>
      <Text style={{ color: t.muted, fontSize: 13 }}>{label}</Text>
      <Text style={{ color: t.text, fontSize: 16 }}>{value}</Text>
    </View>
  );

  return (
    <View style={{ flex: 1, backgroundColor: t.bg, paddingTop: insets.top, padding: 20 }}>
      <Stack.Screen options={{ headerShown: false }} />
      <Pressable accessibilityRole="button" onPress={() => router.back()} style={{ paddingVertical: 12 }}>
        <Text style={{ color: t.accent, fontSize: 16, fontWeight: "600" }}>Back</Text>
      </Pressable>
      <Text style={{ color: t.text, fontSize: 24, fontWeight: "700", marginBottom: 12 }}>Settings</Text>
      {row("Server", session?.origin ?? "")}
      {q.isPending ? (
        <ActivityIndicator color={t.accent} />
      ) : q.isError ? (
        <QueryError error={q.error} onRetry={() => void q.refetch()} />
      ) : (
        <>
          {row("Device name", q.data.name)}
          {row("Account", q.data.userEmail)}
        </>
      )}
      <Pressable
        accessibilityRole="button"
        onPress={disconnect}
        style={{ marginTop: 24, padding: 14, borderRadius: 10, borderWidth: 1, borderColor: t.danger, alignItems: "center" }}
      >
        <Text style={{ color: t.danger, fontWeight: "600" }}>Disconnect</Text>
      </Pressable>
    </View>
  );
}
