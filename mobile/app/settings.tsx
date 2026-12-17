import { useQuery } from "@tanstack/react-query";
import { useEffect } from "react";
import { ActivityIndicator, Alert, ScrollView, View } from "react-native";
import { Text } from "../src/features/text";
import { Button, Panel, Screen } from "../src/features/ui";
import { revokeOnServer } from "../src/features/disconnect";
import { QueryError } from "../src/features/query-error";
import { useSession } from "../src/features/session-context";
import { useTheme } from "../src/features/use-theme";

export default function Settings() {
  const t = useTheme();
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
    <Screen title="Settings" back>
      <ScrollView contentContainerStyle={{ paddingHorizontal: 20, paddingBottom: 20, gap: 20 }}>
      <Panel>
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
      </Panel>
      <Text style={{ color: t.muted, lineHeight: 21 }}>Disconnecting stops folder backups. Files saved to Android Downloads and files in your buckets are kept.</Text>
      <Button label="Disconnect" danger icon="log-out" onPress={disconnect} />
      </ScrollView>
    </Screen>
  );
}
