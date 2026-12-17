import { useState } from "react";
import { Alert, FlatList, View } from "react-native";
import { Text } from "../src/features/text";
import { Destination } from "../src/features/destination";
import { useQueue } from "../src/features/queue-context";
import { Badge, Button, Empty, IconButton, More, Panel, Screen, usePage } from "../src/features/ui";
import { useTheme } from "../src/features/use-theme";

export default function Backups() {
  const t = useTheme();
  const queue = useQueue();
  const [pick, setPick] = useState(false);
  const page = usePage(queue?.maps ?? []);
  return <Screen tab="Backups" title="Backups" action={<Button label="Add folder" icon="plus" onPress={() => setPick(true)} />}>
    {pick && <Destination backup close={() => setPick(false)} />}
    <FlatList contentContainerStyle={{ paddingHorizontal: 20, paddingBottom: 20, gap: 14 }}
      data={page.data} keyExtractor={m => m.id} onEndReached={page.more ? page.next : undefined}
      ListHeaderComponent={<Text style={{ color: t.text2, lineHeight: 21, fontSize: 15 }}>
        Folders are checked every minute while the app is open and when you return. Keep FlexiBuckets open during transfers.
      </Text>}
      ListEmptyComponent={<Empty icon="folder-plus" title="Back up a phone folder" detail="Choose a folder and a bucket. FlexiBuckets uploads new files, including subfolders, and updates the bucket copy when a file changes." />}
      ListFooterComponent={<More onPress={page.more ? page.next : undefined} />}
      renderItem={({ item: m }) => {
        const scanning = queue?.scanning.has(m.id);
        return <Panel>
          <View style={{ flexDirection: "row", alignItems: "center", gap: 12 }}>
            <Badge icon="folder" tint={4} />
            <View style={{ flex: 1, gap: 4 }}>
              <Text style={{ fontSize: 16, fontWeight: "700", color: t.text }}>{m.name}</Text>
              <Text style={{ color: t.text2 }}>To {m.bucketName}/{m.folder}</Text>
            </View>
            <IconButton label="Remove backup" icon="trash-2" onPress={() =>
              Alert.alert("Remove folder backup?", "Pending uploads will stop. Files on your phone and in the bucket will stay where they are.", [
                { text: "Cancel", style: "cancel" },
                { text: "Remove", style: "destructive", onPress: () => queue?.remove(m) },
              ])} />
          </View>
          <Text style={{ color: m.error ? t.danger : t.muted }}>{m.paused ? "Paused" : scanning ? "Checking files…" :
            m.error ?? (m.last ? "Last checked " + new Date(m.last).toLocaleString() : "Waiting to scan")}</Text>
          {!m.paused && !scanning && !m.error && !!m.skipped && <Text style={{ color: t.muted }}>
            {m.skipped === 1 ? "1 file skipped" : `${m.skipped} files skipped`}: names with a leading or trailing space, slash or control character can’t be backed up.</Text>}
          <View style={{ flexDirection: "row", flexWrap: "wrap", gap: 10 }}>
            <Button secondary label={m.paused ? "Resume" : "Pause"} icon={m.paused ? "play" : "pause"} onPress={() => queue?.pauseMap(m)} />
            {!m.paused && <Button secondary label="Scan now" icon="refresh-cw" disabled={scanning} onPress={() => void queue?.scan(m)} />}
          </View>
        </Panel>;
      }} />
  </Screen>;
}
