import Feather from "@expo/vector-icons/Feather";
import { useInfiniteQuery } from "@tanstack/react-query";
import { useLocalSearchParams, useRouter } from "expo-router";
import { useEffect, useMemo, useState } from "react";
import { ActivityIndicator, FlatList, Pressable, ScrollView, View } from "react-native";
import { Text } from "../../src/features/text";
import type { File as RemoteFile, Folder, Listing } from "../../src/api/types";
import { folderNav } from "../../src/domain/folder-nav";
import { formatDate, formatSize } from "../../src/domain/format";
import { previewKind } from "../../src/domain/preview";
import { Destination } from "../../src/features/destination";
import { Preview } from "../../src/features/preview";
import { QueryError } from "../../src/features/query-error";
import { useSession } from "../../src/features/session-context";
import { card } from "../../src/theme";
import { Badge, Empty, IconButton, More, PAGE, Screen } from "../../src/features/ui";
import { useTheme } from "../../src/features/use-theme";

type Row = Folder | RemoteFile;

export default function BucketScreen() {
  const t = useTheme();
  const router = useRouter();
  const { client, guard } = useSession();
  const { id, folder } = useLocalSearchParams<{ id: string; folder?: string }>();
  const [preview, setPreview] = useState<RemoteFile>();
  const [upload, setUpload] = useState(false);
  const [limit, setLimit] = useState(PAGE);
  const q = useInfiniteQuery({
    queryKey: ["list", id, folder ?? null],
    queryFn: ({ pageParam }) => client!.list(id, folder, pageParam || undefined, PAGE),
    initialPageParam: "",
    getNextPageParam: (last: Listing) => last.next || undefined,
    enabled: !!client && !!id, retry: false,
  });
  useEffect(() => { if (q.error) guard(q.error); }, [q.error, guard]);

  const first = q.data?.pages[0];
  const rows = useMemo<Row[]>(() => first ? [...first.folders, ...q.data!.pages.flatMap(p => p.files)] : [], [first, q.data]);
  function openFolder(folderId?: string) {
    const nav = folderNav(folder, folderId, first?.path ?? []);
    if (nav.kind === "push") router.push({ pathname: "/bucket/[id]", params: { id, folder: folderId } });
    else if (nav.kind === "back") router.dismiss(nav.levels);
  }
  const next = rows.length > limit ? () => setLimit(limit + PAGE)
    : q.hasNextPage && !q.isFetching ? () => { setLimit(limit + PAGE); void q.fetchNextPage(); } : undefined;
  // Same icon tints as the web file browser.
  const icons = {
    folder: ["folder", 4], image: ["image", 1], video: ["film", 3],
    audio: ["music", 3], text: ["file-text", 2], pdf: ["file-text", 2], other: ["file", undefined],
  } as const;

  return <Screen tab="Files" back title={first?.folder?.name ?? first?.bucket.name ?? "Files"}
    action={first && first.bucket.access.permission !== "READ_ONLY" ?
      <IconButton icon="upload" label="Upload here" onPress={() => setUpload(true)} /> : null}>
    {preview && <Preview file={preview} close={() => setPreview(undefined)} />}
    {upload && <Destination bucket={id} folder={first?.path.map(p => p.name).join("/")} close={() => setUpload(false)} />}
    {first && <ScrollView horizontal showsHorizontalScrollIndicator={false} style={{ flexGrow: 0 }}
      contentContainerStyle={{ paddingHorizontal: 20, paddingBottom: 14, gap: 4, alignItems: "center" }}>
      {[{ name: first.bucket.name, id: "" }, ...first.path].map((crumb, i) => (
        <Pressable key={crumb.id} accessibilityRole="button" onPress={() => openFolder(crumb.id || undefined)}
          style={{ flexDirection: "row", gap: 6, paddingVertical: 8, alignItems: "center" }}>
          <Feather name={i ? "chevron-right" : "database"} color={t.muted} size={15} />
          <Text style={{ fontWeight: i === first.path.length ? "700" : "600", fontSize: 14, color: i === first.path.length ? t.text : t.accent }}>{crumb.name}</Text>
        </Pressable>))}
    </ScrollView>}
    {q.isPending ? <ActivityIndicator color={t.accent} /> : q.isError && !q.isFetchNextPageError ?
      <QueryError error={q.error} onRetry={() => void q.refetch()} /> :
      <FlatList<Row> data={rows.slice(0, limit)} keyExtractor={item => item.id}
        style={{ paddingHorizontal: 16 }} contentContainerStyle={{ ...card(t), overflow: "hidden", marginBottom: 16 }}
        refreshing={q.isRefetching && !q.isFetchingNextPage} onRefresh={() => void q.refetch()}
        onEndReachedThreshold={0.6} onEndReached={q.isFetchNextPageError ? undefined : next}
        ListEmptyComponent={<Empty icon="folder" title="This folder is empty" detail="Files and subfolders will appear here." />}
        ListFooterComponent={q.isFetchNextPageError ? <QueryError error={q.error} onRetry={() => void q.fetchNextPage()} />
          : <More busy={q.isFetchingNextPage} onPress={next} />}
        renderItem={({ item }) => {
          const isFile = "type" in item;
          const [icon, tint] = icons[isFile ? previewKind(item.type, item.name) : "folder"];
          return <Pressable accessibilityRole="button" onPress={() => isFile ? setPreview(item) : openFolder(item.id)}
            style={({ pressed }) => ({ flexDirection: "row", paddingHorizontal: 14, paddingVertical: 12, gap: 12,
              alignItems: "center", borderBottomWidth: 1, borderColor: t.line2, backgroundColor: pressed ? t.hover : t.card })}>
            <Badge icon={icon} tint={tint} size={40} />
            <View style={{ flex: 1, gap: 4 }}>
              <Text style={{ color: t.text, fontWeight: "600", fontSize: 15 }} numberOfLines={1}>{item.name}</Text>
              <Text style={{ color: t.muted, fontSize: 13 }}>
                {isFile ? formatSize(item.size) : item.items + (item.items === 1 ? " item" : " items")} · {formatDate(item.updatedAt)}
              </Text>
            </View>
            <Feather name={isFile ? "eye" : "chevron-right"} color={t.muted} size={18} />
          </Pressable>;
        }} />}
  </Screen>;
}
