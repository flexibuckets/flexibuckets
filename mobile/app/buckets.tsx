import Feather from "@expo/vector-icons/Feather";
import { useQuery } from "@tanstack/react-query";
import { useRouter } from "expo-router";
import { useEffect, useState } from "react";
import { ActivityIndicator, FlatList, Pressable, Text, View } from "react-native";
import { Destination } from "../src/features/destination";
import { QueryError } from "../src/features/query-error";
import { useSession } from "../src/features/session-context";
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
    <View style={{ marginHorizontal: 20, marginBottom: 22, padding: 20, backgroundColor: t.ink, borderRadius: 23, overflow: "hidden" }}>
      <View style={{ position: "absolute", right: 14, top: 10, transform: [{ rotate: "-12deg" }] }}>
        <Feather name="layers" size={106} color="#FFFFFF23" />
      </View>
      <View style={{ flexDirection: "row", alignItems: "center", gap: 8 }}>
        <Feather name="server" size={15} color="#F5B6A8" />
        <Text style={{ color: "#DCE5F7", fontSize: 13, fontWeight: "600" }}>Connected server</Text>
      </View>
      <Text numberOfLines={1} style={{ color: "white", fontSize: 22, fontWeight: "700", marginTop: 9, paddingRight: 28 }}>
        {session?.origin.replace(/^https?:\/\//, "")}
      </Text>
    </View>
    <View style={{ flexDirection: "row", marginHorizontal: 21, marginBottom: 12, alignItems: "center", gap: 8 }}>
      <Text style={{ fontWeight: "700", color: t.text, fontSize: 18 }}>Buckets</Text>
      {q.data && <Text style={{ color: t.muted, fontSize: 14 }}>{q.data.length}</Text>}
    </View>
    {q.isPending ? <ActivityIndicator color={t.accent} /> : q.isError ? <QueryError error={q.error} onRetry={() => void q.refetch()} /> :
      <FlatList data={page.data} keyExtractor={b => b.id} contentContainerStyle={{ paddingHorizontal: 20, paddingBottom: 22 }}
        refreshing={q.isRefetching} onRefresh={() => void q.refetch()} onEndReached={page.more ? page.next : undefined}
        ListFooterComponent={<More onPress={page.more ? page.next : undefined} />}
        ListEmptyComponent={<Empty icon="database" title="No buckets yet" detail="Connect a bucket in the web app to see your files here." />}
        renderItem={({ item, index }) => <Pressable accessibilityRole="button"
          onPress={() => router.push({ pathname: "/bucket/[id]", params: { id: item.id } })}
          style={({ pressed }) => ({ flexDirection: "row", alignItems: "center", gap: 14, backgroundColor: pressed ? t.hover : t.card,
            padding: 16, borderWidth: 1, borderColor: t.line, borderRadius: 18, marginBottom: 10 })}>
          <Badge icon="database" color={[t.blue, t.violet, t.green][index % 3]} size={48} />
          <View style={{ flex: 1, gap: 4 }}>
            <Text style={{ color: t.text, fontWeight: "700", fontSize: 17 }} numberOfLines={1}>{item.name}</Text>
            <Text style={{ color: t.muted }}>{access[item.permission] ?? item.permission}</Text>
          </View>
          <Feather name="chevron-right" color={t.muted} size={20} />
        </Pressable>} />}
  </Screen>;
}
