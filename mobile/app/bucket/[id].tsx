import { useInfiniteQuery } from "@tanstack/react-query";
import { Stack, useLocalSearchParams, useRouter } from "expo-router";
import * as Sharing from "expo-sharing";
import { useEffect, useState } from "react";
import { ActivityIndicator, FlatList, Pressable, ScrollView, Text, View } from "react-native";
import { useSafeAreaInsets } from "react-native-safe-area-context";
import type { File as BucketFile, Folder, Listing } from "../../src/api/types";
import { folderNav } from "../../src/domain/folder-nav";
import { formatDate, formatSize } from "../../src/domain/format";
import { StorageRefused, StorageUnreachable, downloadErrorCopy, downloadFile, hasSpaceFor } from "../../src/features/download";
import { QueryError, READ_OFF_COPY, isReadOff } from "../../src/features/query-error";
import { useSession } from "../../src/features/session-context";
import { useTheme } from "../../src/features/use-theme";

type Row = { kind: "folder"; folder: Folder } | { kind: "file"; file: BucketFile };

type Dl =
  | { state: "idle" }
  | { state: "working"; fileId: string; done: number; total: number }
  | { state: "ready"; fileId: string; uri: string; type: string; name: string }
  | { state: "error"; fileId: string; message: string };

/** Host of a URL without relying on the URL class. */
function hostOf(url: string): string {
  const m = /^[a-z][a-z0-9+.-]*:\/\/(?:[^/@]*@)?([^/?#]+)/i.exec(url);
  return m ? m[1] : "";
}

export default function BucketScreen() {
  const t = useTheme();
  const router = useRouter();
  const insets = useSafeAreaInsets();
  const { client, guard } = useSession();
  const { id, folder } = useLocalSearchParams<{ id: string; folder?: string }>();
  const [dl, setDl] = useState<Dl>({ state: "idle" });

  const q = useInfiniteQuery({
    queryKey: ["list", id, folder ?? null],
    queryFn: ({ pageParam }) => client!.list(id, folder, pageParam || undefined),
    initialPageParam: "",
    getNextPageParam: (last: Listing) => last.next || undefined,
    enabled: !!client && !!id,
    retry: false,
  });

  useEffect(() => {
    if (q.error) guard(q.error);
  }, [q.error, guard]);

  const first = q.data?.pages[0];
  const rows: Row[] = first
    ? [
        ...first.folders.map((f): Row => ({ kind: "folder", folder: f })),
        ...q.data!.pages.flatMap((p) => p.files.map((f): Row => ({ kind: "file", file: f }))),
      ]
    : [];

  function openFolder(folderId?: string) {
    const nav = folderNav(folder, folderId, first?.path ?? []);
    if (nav.kind === "push") router.push({ pathname: "/bucket/[id]", params: folderId ? { id, folder: folderId } : { id } });
    else if (nav.kind === "back") router.dismiss(nav.levels);
  }

  async function onFile(file: BucketFile) {
    if (!client || dl.state === "working") return;
    if (!hasSpaceFor(file.size)) {
      setDl({ state: "error", fileId: file.id, message: "Not enough free space on this phone" });
      return;
    }
    setDl({ state: "working", fileId: file.id, done: 0, total: file.size });
    let host = "";
    try {
      const { url, name } = await client.download(file.id);
      host = hostOf(url);
      const { uri } = await downloadFile(url, name || file.name, (done, total) =>
        setDl({ state: "working", fileId: file.id, done, total: total > 0 ? total : file.size }),
      );
      setDl({ state: "ready", fileId: file.id, uri, type: file.type, name: file.name });
    } catch (e) {
      if (guard(e)) return;
      const message =
        isReadOff(e)
          ? READ_OFF_COPY
          : e instanceof StorageUnreachable || e instanceof StorageRefused
            ? downloadErrorCopy(e, host)
            : e instanceof Error
              ? e.message
              : "Download failed";
      setDl({ state: "error", fileId: file.id, message });
    }
  }

  async function onOpen() {
    if (dl.state !== "ready") return;
    try {
      await Sharing.shareAsync(dl.uri, { mimeType: dl.type || undefined });
    } catch {
      setDl({ state: "error", fileId: dl.fileId, message: "Couldn't open this file" });
    }
  }

  return (
    <View style={{ flex: 1, backgroundColor: t.bg, paddingTop: insets.top }}>
      <Stack.Screen options={{ headerShown: false }} />
      <View style={{ flexDirection: "row", alignItems: "center", gap: 12, padding: 20, paddingBottom: 8 }}>
        <Pressable accessibilityRole="button" onPress={() => router.back()}>
          <Text style={{ color: t.accent, fontSize: 16, fontWeight: "600" }}>Back</Text>
        </Pressable>
        <Text style={{ color: t.text, fontSize: 20, fontWeight: "700", flex: 1 }} numberOfLines={1}>
          {first?.bucket.name ?? ""}
        </Text>
      </View>
      {first ? (
        <ScrollView horizontal showsHorizontalScrollIndicator={false} style={{ flexGrow: 0 }} contentContainerStyle={{ paddingHorizontal: 20, paddingBottom: 8, gap: 6, alignItems: "center" }}>
          <Pressable accessibilityRole="button" onPress={() => openFolder(undefined)}>
            <Text style={{ color: first.path.length ? t.accent : t.text }}>{first.bucket.name}</Text>
          </Pressable>
          {first.path.map((c, i) => (
            <View key={c.id} style={{ flexDirection: "row", gap: 6 }}>
              <Text style={{ color: t.muted }}>/</Text>
              <Pressable accessibilityRole="button" onPress={() => openFolder(c.id)}>
                <Text style={{ color: i < first.path.length - 1 ? t.accent : t.text }}>{c.name}</Text>
              </Pressable>
            </View>
          ))}
        </ScrollView>
      ) : null}

      {dl.state !== "idle" ? (
        <View style={{ marginHorizontal: 20, marginBottom: 8, padding: 12, backgroundColor: t.card, borderRadius: 10, borderColor: t.line, borderWidth: 1, gap: 8 }}>
          {dl.state === "working" ? (
            <>
              <Text style={{ color: t.text }}>
                Downloading {formatSize(dl.done)} of {formatSize(dl.total)}
              </Text>
              <View style={{ height: 6, borderRadius: 3, backgroundColor: t.track, overflow: "hidden" }}>
                <View style={{ height: 6, backgroundColor: t.accent, width: `${dl.total > 0 ? Math.min(100, (dl.done / dl.total) * 100) : 0}%` }} />
              </View>
            </>
          ) : dl.state === "ready" ? (
            <>
              <Text style={{ color: t.text }} numberOfLines={1}>{dl.name}</Text>
              <Pressable accessibilityRole="button" onPress={() => void onOpen()} style={{ backgroundColor: t.accent, padding: 10, borderRadius: 8, alignItems: "center" }}>
                <Text style={{ color: t.onAccent, fontWeight: "600" }}>Open or share</Text>
              </Pressable>
            </>
          ) : (
            <Text style={{ color: t.danger }}>{dl.message}</Text>
          )}
        </View>
      ) : null}

      {q.isPending ? (
        <ActivityIndicator color={t.accent} style={{ marginTop: 40 }} />
      ) : q.isError ? (
        <QueryError error={q.error} onRetry={() => void q.refetch()} />
      ) : (
        <FlatList
          data={rows}
          keyExtractor={(r) => (r.kind === "folder" ? `d:${r.folder.id}` : `f:${r.file.id}`)}
          refreshing={q.isRefetching && !q.isFetchingNextPage}
          onRefresh={() => void q.refetch()}
          onEndReached={() => {
            if (q.hasNextPage && !q.isFetchingNextPage) void q.fetchNextPage();
          }}
          ListEmptyComponent={<Text style={{ color: t.muted, textAlign: "center", marginTop: 40 }}>This folder is empty</Text>}
          renderItem={({ item }) =>
            item.kind === "folder" ? (
              <Pressable accessibilityRole="button" onPress={() => openFolder(item.folder.id)} style={rowStyle(t)}>
                <Text style={{ color: t.text, fontSize: 16, fontWeight: "600" }} numberOfLines={1}>{item.folder.name}</Text>
                <Text style={{ color: t.muted, marginTop: 2 }}>Folder</Text>
              </Pressable>
            ) : (
              <Pressable accessibilityRole="button" onPress={() => void onFile(item.file)} style={rowStyle(t)}>
                <Text style={{ color: t.text, fontSize: 16 }} numberOfLines={1}>{item.file.name}</Text>
                <Text style={{ color: t.muted, marginTop: 2 }}>
                  {formatSize(item.file.size)} · {formatDate(item.file.updatedAt)}
                </Text>
              </Pressable>
            )
          }
          ListFooterComponent={q.isFetchingNextPage ? <ActivityIndicator color={t.accent} style={{ margin: 16 }} /> : undefined}
        />
      )}
    </View>
  );
}

function rowStyle(t: ReturnType<typeof useTheme>) {
  return {
    marginHorizontal: 20,
    marginBottom: 8,
    padding: 14,
    backgroundColor: t.card,
    borderColor: t.line,
    borderWidth: 1,
    borderRadius: 12,
  } as const;
}
