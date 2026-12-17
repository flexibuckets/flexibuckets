import { useQuery } from "@tanstack/react-query";
import { Link, Stack, useRouter } from "expo-router";
import { useEffect } from "react";
import { ActivityIndicator, FlatList, Pressable, Text, View } from "react-native";
import { useSafeAreaInsets } from "react-native-safe-area-context";
import { QueryError } from "../src/features/query-error";
import { useSession } from "../src/features/session-context";
import { useTheme } from "../src/features/use-theme";

const PERMISSION_LABEL: Record<string, string> = {
  READ_ONLY: "Read only",
  READ_WRITE: "Read & write",
  FULL_ACCESS: "Full access",
};

export default function Buckets() {
  const t = useTheme();
  const router = useRouter();
  const insets = useSafeAreaInsets();
  const { client, guard } = useSession();
  const q = useQuery({
    queryKey: ["buckets"],
    queryFn: () => client!.buckets(),
    enabled: !!client,
    retry: false,
  });

  useEffect(() => {
    if (q.error) guard(q.error);
  }, [q.error, guard]);

  return (
    <View style={{ flex: 1, backgroundColor: t.bg, paddingTop: insets.top }}>
      <Stack.Screen options={{ headerShown: false }} />
      <View style={{ flexDirection: "row", alignItems: "center", justifyContent: "space-between", padding: 20 }}>
        <Text style={{ color: t.text, fontSize: 24, fontWeight: "700" }}>Buckets</Text>
        <Link href="/settings" style={{ color: t.accent, fontSize: 16, fontWeight: "600" }}>
          Settings
        </Link>
      </View>
      {q.isPending ? (
        <ActivityIndicator color={t.accent} style={{ marginTop: 40 }} />
      ) : q.isError ? (
        <QueryError error={q.error} onRetry={() => void q.refetch()} />
      ) : (
        <FlatList
          data={q.data}
          keyExtractor={(b) => b.id}
          refreshing={q.isRefetching}
          onRefresh={() => void q.refetch()}
          ListEmptyComponent={
            <Text style={{ color: t.muted, textAlign: "center", marginTop: 40, fontSize: 16 }}>No buckets yet</Text>
          }
          renderItem={({ item }) => (
            <Pressable
              accessibilityRole="button"
              onPress={() => router.push({ pathname: "/bucket/[id]", params: { id: item.id } })}
              style={{
                marginHorizontal: 20,
                marginBottom: 10,
                padding: 16,
                backgroundColor: t.card,
                borderColor: t.line,
                borderWidth: 1,
                borderRadius: 12,
              }}
            >
              <Text style={{ color: t.text, fontSize: 16, fontWeight: "600" }}>{item.name}</Text>
              <Text style={{ color: t.muted, marginTop: 2 }}>{PERMISSION_LABEL[item.permission] ?? item.permission}</Text>
            </Pressable>
          )}
        />
      )}
    </View>
  );
}
