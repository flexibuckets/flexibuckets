import Feather from "@expo/vector-icons/Feather";
import { Directory, File, Paths } from "expo-file-system";
import { useRouter } from "expo-router";
import { useVideoPlayer, VideoView } from "expo-video";
import { useEffect, useState } from "react";
import { ActivityIndicator, Image, Modal, ScrollView, View } from "react-native";
import { Text } from "./text";
import { useSafeAreaInsets } from "react-native-safe-area-context";
import type { File as RemoteFile } from "../api/types";
import { formatDate, formatSize } from "../domain/format";
import { previewKind } from "../domain/preview";
import { phone } from "./phone-files";
import { failure } from "./queue";
import { useQueue } from "./queue-context";
import { useSession } from "./session-context";
import { Button, Empty, IconButton } from "./ui";
import { useTheme } from "./use-theme";

function Player({ url }: { url: string }) {
  const player = useVideoPlayer(url);
  const [failed, setFailed] = useState(false);
  useEffect(() => {
    const sub = player.addListener("statusChange", e => setFailed(e.status === "error"));
    return () => sub.remove();
  }, [player]);
  if (failed) return <Empty icon="film" title="Can’t play this file" detail="Download it to open with another app." />;
  return <VideoView player={player} style={{ flex: 1 }} nativeControls />;
}

// Android's image loader has no timeout of its own: storage that drops the
// connection leaves the preview blank for minutes. Give up after this long.
export const IMAGE_TIMEOUT_MS = 30_000;

function Picture({ url, fail }: { url: string; fail: (message: string) => void }) {
  const [loaded, setLoaded] = useState(false);
  const t = useTheme();
  useEffect(() => setLoaded(false), [url]);
  useEffect(() => {
    if (loaded) return;
    const timer = setTimeout(() => fail("The image took too long to load. Check your connection and try again."), IMAGE_TIMEOUT_MS);
    return () => clearTimeout(timer);
  }, [url, fail, loaded]);
  return <View style={{ flex: 1 }}>
    <Image testID="preview-image" style={{ flex: 1 }} resizeMode="contain" source={{ uri: url }}
      onLoad={() => setLoaded(true)} onError={() => fail("Can’t display this image.")} />
    {!loaded && <View style={{ position: "absolute", top: 0, right: 0, bottom: 0, left: 0, alignItems: "center", justifyContent: "center" }}>
      <ActivityIndicator accessibilityLabel="Loading preview" color={t.accent} />
    </View>}
  </View>;
}

function Pdf({ url }: { url: string }) {
  const [page, setPage] = useState(0);
  const [doc, setDoc] = useState("");
  const [result, setResult] = useState<{ uri: string; pages: number }>();
  const [error, setError] = useState(false);
  const t = useTheme();
  useEffect(() => {
    const dir = new Directory(Paths.cache, "previews", String(Date.now()));
    dir.create({ intermediates: true });
    const abort = new AbortController();
    File.downloadFileAsync(url, new File(dir, "view.pdf"), { signal: abort.signal })
      .then(file => setDoc(file.uri)).catch(() => setError(true));
    return () => {
      abort.abort();
      try { if (dir.exists) dir.delete(); } catch { /* cache may have been evicted */ }
    };
  }, [url]);
  useEffect(() => {
    if (!doc) return;
    let alive = true;
    phone.pdfPage(doc, page).then(r => { if (alive) setResult(r); }).catch(() => setError(true));
    return () => { alive = false; };
  }, [doc, page]);
  if (error) return <Empty icon="file" title="Can’t preview this PDF" detail="Download it to open in a PDF reader." />;
  if (!result) return <ActivityIndicator color={t.accent} />;
  return <>
    <Image resizeMode="contain" source={{ uri: result.uri }} style={{ flex: 1 }} />
    <View style={{ flexDirection: "row", alignItems: "center", justifyContent: "space-between", padding: 14 }}>
      <Button secondary label="Previous" disabled={!page} onPress={() => setPage(page - 1)} />
      <Text style={{ color: t.text }}>{page + 1} / {result.pages}</Text>
      <Button secondary label="Next" disabled={page + 1 >= result.pages} onPress={() => setPage(page + 1)} />
    </View>
  </>;
}

export function Preview({ file, close }: { file: RemoteFile; close: () => void }) {
  const t = useTheme();
  const safe = useSafeAreaInsets();
  const queue = useQueue();
  const router = useRouter();
  const { client, guard } = useSession();
  const kind = previewKind(file.type, file.name);
  const [url, setUrl] = useState("");
  const [text, setText] = useState<string>();
  const [error, setError] = useState("");
  const unsupported = kind === "other" || (kind === "pdf" && file.size > 50 * 1024 * 1024)
    || (kind === "text" && file.size > 1024 * 1024);
  useEffect(() => {
    if (unsupported || !client) return;
    const abort = new AbortController();
    client.preview(file.id).then(async link => {
      if (abort.signal.aborted) return;
      if (kind === "text") {
        const res = await fetch(link.url, { signal: abort.signal, headers: { Range: "bytes=0-1048575" } });
        if (!res.ok) throw new Error();
        setText(await res.text());
      } else setUrl(link.url);
    }).catch(e => { if (!abort.signal.aborted && !guard(e)) setError(failure(e)); });
    return () => abort.abort();
  }, [client, file.id, guard, kind, unsupported]);

  return <Modal visible onRequestClose={close} animationType="slide">
    <View style={{ flex: 1, backgroundColor: t.bg, paddingTop: safe.top, paddingBottom: safe.bottom }}>
      <View style={{ flexDirection: "row", alignItems: "center", gap: 12, padding: 18 }}>
        <IconButton label="Close preview" icon="x" onPress={close} />
        <Text numberOfLines={2} style={{ flex: 1, fontWeight: "700", fontSize: 17, color: t.text }}>{file.name}</Text>
      </View>
      <View style={{ flex: 1, justifyContent: "center", backgroundColor: t.hover }}>
        {error ? <Empty icon="alert-circle" title="Preview unavailable" detail={error} />
          : unsupported ? <Empty icon="file" title="No preview available" detail="Download this file to open it in another app." />
          : text !== undefined ? <ScrollView contentContainerStyle={{ padding: 18 }}>
              <Text selectable style={{ color: t.text, fontFamily: "monospace", lineHeight: 21 }}>{text}</Text>
            </ScrollView>
          : !url ? <ActivityIndicator color={t.accent} />
          : kind === "image" ? <Picture url={url} fail={setError} />
          : kind === "pdf" ? <Pdf url={url} /> : <Player url={url} />}
      </View>
      <View style={{ padding: 20, gap: 16, backgroundColor: t.card }}>
        <View style={{ flexDirection: "row", alignItems: "center", gap: 10 }}>
          <Feather name="info" size={17} color={t.muted} />
          <Text numberOfLines={1} style={{ flex: 1, color: t.text2 }}>{formatSize(file.size)} · {formatDate(file.updatedAt)} · {file.type || "File"}</Text>
        </View>
        <Button label="Download" icon="download" disabled={!queue} onPress={() => {
          queue?.download(file);
          close();
          router.push("/transfers");
        }} />
      </View>
    </View>
  </Modal>;
}
