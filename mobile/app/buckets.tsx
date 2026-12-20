import Feather from "@expo/vector-icons/Feather";
import { useQuery } from "@tanstack/react-query";
import { useRouter } from "expo-router";
import { useEffect, useState } from "react";
import { ActivityIndicator, FlatList, Pressable, View } from "react-native";
import { Text } from "../src/features/text";
import { Destination } from "../src/features/destination";
import { QueryError } from "../src/features/query-error";
import { useSession } from "../src/features/session-context";
import { card, font } from "../src/theme";
import { Badge, Button, Empty, More, Screen, usePage } from "../src/features/ui";
import { useTheme } from "../src/features/use-theme";

const access: Record<string, string> = { READ_ONLY: "Read only", READ_WRITE: "Read & write", FULL_ACCESS: "Full access" };

export default function Buckets() {
  const t = useTheme();
  const router = useRouter();
  const { client, guard, session } = useSession();
  const [upload, setUpload] = useState(false);
  const q = useQuery({ queryKey: ["buckets"], queryFn: () => client!.buckets(), enabled: !!client, retry: false });
  useEffect(() => { if (q.error) guard(q.error); }, [q.error, guard]);
  const page = usePage(q.data ?? []);

  return <Screen title="My files" tab="Files" action={<Button label="Upload" icon="upload" onPress={() => setUpload(true)} />}>
    {upload && <Destination close={() => setUpload(false)} />}
    <View style={{ flexDirection: "row", alignItems: "center", gap: 6, marginHorizontal: 20, marginTop: -8, marginBottom: 18 }}>
      <Feather name="server" size={14} color={t.muted} />
      <Text numberOfLines={1} style={{ color: t.muted, fontSize: 13, flexShrink: 1 }}>
        Connected to {session?.origin.replace(/^https?:\/\//, "")}
      </Text>
    </View>
    <View style={{ flexDirection: "row", marginHorizontal: 21, marginBottom: 12, alignItems: "center", gap: 8 }}>
      <Text style={{ fontFamily: font.serif, color: t.text, fontSize: 20 }}>Buckets</Text>
      {q.data && <Text style={{ color: t.muted, fontSize: 14 }}>{q.data.length}</Text>}
    </View>
    {q.isPending ? <ActivityIndicator color={t.accent} /> : q.isError ? <QueryError error={q.error} onRetry={() => void q.refetch()} /> :
      <FlatList data={page.data} keyExtractor={b => b.id} contentContainerStyle={{ paddingHorizontal: 20, paddingBottom: 22 }}
        refreshing={q.isRefetching} onRefresh={() => void q.refetch()} onEndReached={page.more ? page.next : undefined}
        ListFooterComponent={<More onPress={page.more ? page.next : undefined} />}
        ListEmptyComponent={<Empty icon="database" title="No buckets yet" detail="Connect a bucket in the web app to see your files here." />}
        renderItem={({ item, index }) => <Pressable accessibilityRole="button"
          onPress={() => router.push({ pathname: "/bucket/[id]", params: { id: item.id } })}
          style={({ pressed }) => ({ flexDirection: "row", alignItems: "center", gap: 14,
            padding: 14, ...card(t), backgroundColor: pressed ? t.hover : t.card, marginBottom: 10 })}>
          <Badge icon="box" tint={([1, 2, 3, 4] as const)[index % 4]} size={44} />
          <View style={{ flex: 1, gap: 4 }}>
            <Text style={{ color: t.text, fontWeight: "700", fontSize: 16 }} numberOfLines={1}>{item.name}</Text>
            <Text style={{ color: t.muted }}>{access[item.permission] ?? item.permission}</Text>
          </View>
          <Feather name="chevron-right" color={t.muted} size={20} />
        </Pressable>} />}
  </Screen>;
}
