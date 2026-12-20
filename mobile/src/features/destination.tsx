import Feather from "@expo/vector-icons/Feather";
import { useQuery } from "@tanstack/react-query";
import { Directory, File } from "expo-file-system";
import { useRouter } from "expo-router";
import { useEffect, useState } from "react";
import { ActivityIndicator, Modal, Pressable, ScrollView, View } from "react-native";
import { Text, TextInput } from "./text";
import { font } from "../theme";
import { useSafeAreaInsets } from "react-native-safe-area-context";
import type { WriteBucket } from "../api/types";
import { relativePath, validFolder, writableAt } from "../domain/transfers";
import { phone } from "./phone-files";
import { QueryError } from "./query-error";
import { useQueue } from "./queue-context";
import { useSession } from "./session-context";
import { Button, Empty, IconButton, More, Panel, usePage } from "./ui";
import { useTheme } from "./use-theme";

export function Destination({ close, backup = false, bucket, folder = "" }: {
  close: () => void; backup?: boolean; bucket?: string; folder?: string;
}) {
  const t = useTheme();
  const { client, guard } = useSession();
  const queue = useQueue();
  const safe = useSafeAreaInsets();
  const router = useRouter();
  const [selected, setSelected] = useState(bucket);
  const [path, setPath] = useState(folder);
  const [error, setError] = useState("");
  const [busy, setBusy] = useState(false);
  const q = useQuery({ queryKey: ["writable"], queryFn: () => client!.writable(), retry: false });
  useEffect(() => { if (q.error) guard(q.error); }, [q.error, guard]);
  const options = q.data?.filter(b => b.prefixes === null || b.prefixes.length) ?? [];
  const page = usePage(options);
  const dest = options.find(b => b.id === selected) ?? (!selected && options.length === 1 ? options[0] : undefined);
  const allowed = dest && validFolder(path) && writableAt(dest, path);
  const choose = (b: WriteBucket) => {
    setSelected(b.id);
    setPath(b.prefixes?.[0] ?? "");
    setError("");
  };

  async function pick() {
    if (!queue || !dest || !allowed || busy) return;
    setBusy(true);
    setError("");
    try {
      if (backup) {
        const dir = await Directory.pickDirectoryAsync();
        const source = await phone.stat(dir.uri);
        queue.addMapping({ uri: dir.uri, name: source.name, bucket: dest.id, bucketName: dest.name, folder: path });
      } else {
        const choice = await File.pickFileAsync({ multipleFiles: true });
        if (choice.canceled) return;
        const sources = [];
        for (const file of choice.result) sources.push(await phone.stat(file.uri));
        for (const source of sources) queue.enqueue(source, dest.id, relativePath(path, source.name));
      }
      close();
      if (!backup) router.push("/transfers");
    } catch (e) {
      if (e instanceof Error && /cancel/i.test(e.message)) return;
      setError(e instanceof Error && e.message === "This folder is already set up." ? e.message : "Can’t access this selection. Try another location.");
    } finally {
      setBusy(false);
    }
  }

  return <Modal visible animationType="slide" onRequestClose={close}>
    <View style={{ flex: 1, paddingTop: safe.top, paddingBottom: safe.bottom, backgroundColor: t.bg }}>
      <ScrollView keyboardShouldPersistTaps="handled" contentContainerStyle={{ padding: 20, gap: 20 }}>
        <View style={{ flexDirection: "row", alignItems: "center", gap: 12 }}>
          <IconButton icon="x" label="Cancel" onPress={close} />
          <Text style={{ color: t.text, fontFamily: font.serif, fontSize: 24 }}>{backup ? "New folder backup" : "Upload files"}</Text>
        </View>
        {q.isPending ? <ActivityIndicator color={t.accent} /> : q.isError ? <QueryError error={q.error} onRetry={() => void q.refetch()} />
          : !options.length ? <Empty icon="lock" title="No writable buckets" detail="Check this device’s write permissions in Settings → Devices on the web." />
          : <>
            <Panel>
              <Text style={{ fontFamily: font.serif, color: t.text, fontSize: 20 }}>Destination bucket</Text>
              {page.data.map(b => <Pressable key={b.id} onPress={() => choose(b)} accessibilityRole="radio"
                accessibilityState={{ checked: dest?.id === b.id }}
                style={{ flexDirection: "row", alignItems: "center", gap: 10, minHeight: 44 }}>
                <Feather name="database" size={19} color={t.t3} />
                <Text style={{ color: t.text, flex: 1, fontSize: 16 }}>{b.name}</Text>
                <Feather name={dest?.id === b.id ? "check-circle" : "circle"} color={dest?.id === b.id ? t.accent : t.muted} size={21} />
              </Pressable>)}
              {page.more && <More onPress={page.next} />}
            </Panel>
            {dest && <Panel>
              <Text style={{ fontFamily: font.serif, color: t.text, fontSize: 20 }}>Destination folder</Text>
              <TextInput value={path} autoCapitalize="none" autoCorrect={false} onChangeText={setPath} placeholder="Bucket root"
                placeholderTextColor={t.muted} style={{ color: t.text, fontSize: 16, backgroundColor: t.bg, borderWidth: 1,
                  borderColor: t.line, borderRadius: 12, padding: 12 }} />
              {dest.prefixes?.map(p => <Pressable key={p} onPress={() => setPath(p)} style={{ paddingVertical: 9 }}>
                <Text style={{ color: t.t3 }}>{p || "Bucket root"}</Text></Pressable>)}
              {!allowed && <Text style={{ color: t.danger }}>Choose an approved folder or a valid subfolder.</Text>}
            </Panel>}
            {bucket && !options.some(b => b.id === bucket) && <Text style={{ color: t.muted }}>This bucket is read-only. Select a different destination.</Text>}
            <Text style={{ color: t.text2, lineHeight: 21 }}>{backup
              ? "Choose a phone folder next. New files are uploaded here while the app is open, and changed files replace their earlier upload. Deleting a file on the phone keeps its backup."
              : "Choose one or more files on your phone. Existing files are kept and new copies get a numbered name."}</Text>
            {!!error && <Text style={{ color: t.danger }}>{error}</Text>}
            <Button icon={backup ? "folder-plus" : "upload"} label={backup ? "Choose phone folder" : "Choose files"}
              onPress={pick} disabled={!allowed || busy || !queue} />
          </>}
      </ScrollView>
    </View>
  </Modal>;
}
