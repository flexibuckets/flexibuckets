import { File } from "expo-file-system";
import * as Sharing from "expo-sharing";
import { useState } from "react";
import { Alert, FlatList, View } from "react-native";
import { Text } from "../src/features/text";
import { formatSize } from "../src/domain/format";
import { Destination } from "../src/features/destination";
import type { Job, TransferQueue } from "../src/features/queue";
import { useQueue } from "../src/features/queue-context";
import { Badge, Button, Empty, More, PAGE, Panel, Screen } from "../src/features/ui";
import { useTheme } from "../src/features/use-theme";

function TransferCard({ job, queue }: { job: Job; queue: TransferQueue }) {
  const t = useTheme();
  const working = job.state === "working";
  const complete = job.state === "done";
  const blocked = queue.maps.some(m => m.id === job.mapping && m.paused);
  const local = complete && job.local && new File(job.local).exists;
  const percent = job.size ? Math.min(100, Math.floor(job.done * 100 / job.size)) : 0;
  const status = complete ? job.remote ? job.saved ? "Saved to Downloads" : local ? "Ready to share" : "Cache cleared"
    : "Uploaded" : blocked ? "Backup paused" : working ? percent + "%" : job.state === "waiting" ? "Queued"
    : job.state === "paused" ? "Paused" : "Failed";
  return <Panel>
    <View style={{ flexDirection: "row", alignItems: "center", gap: 12 }}>
      <Badge icon={job.remote ? "download" : job.mapping ? "cloud" : "upload"} tint={job.remote ? 3 : job.mapping ? 2 : 1} />
      <View style={{ flex: 1, gap: 4 }}>
        <Text style={{ color: t.text, fontWeight: "700", fontSize: 15 }} numberOfLines={2}>{job.name}</Text>
        <Text style={{ color: t.muted, fontSize: 13 }}>{job.remote ? "Download" : job.mapping ? "Folder backup" : "Upload"} · {formatSize(job.size)}</Text>
      </View>
    </View>
    {working && <View style={{ height: 6, borderRadius: 4, backgroundColor: t.track }}>
      <View style={{ width: percent + "%" as `${number}%`, height: 6, backgroundColor: t.accent, borderRadius: 4 }} />
    </View>}
    {!!job.error && <Text style={{ color: t.danger }}>{job.error}</Text>}
    <View style={{ flexDirection: "row", alignItems: "center", gap: 8, flexWrap: "wrap" }}>
      <Text style={{ color: complete ? t.t2 : t.text2, fontWeight: "600", flexGrow: 1 }}>{status}</Text>
      {local && <Button label="Open or share" icon="share" secondary onPress={() =>
        void Sharing.shareAsync(job.local!, { mimeType: job.type || undefined }).catch(() => Alert.alert("Couldn’t share this file"))} />}
      {!complete && !blocked && (job.state === "error" || job.state === "paused"
        ? <Button label={job.state === "error" ? "Retry" : "Resume"} icon="play" secondary onPress={() => queue.retry(job)} />
        : <Button label="Pause" icon="pause" secondary onPress={() => queue.pause(job)} />)}
    </View>
  </Panel>;
}

export default function Transfers() {
  const queue = useQueue();
  const [limit, setLimit] = useState(PAGE);
  const [pick, setPick] = useState(false);
  const rows = queue?.page(limit + 1) ?? [];
  const next = rows.length > limit ? () => setLimit(limit + PAGE) : undefined;
  return <Screen tab="Transfers" title="Transfers" action={<Button label="Upload" icon="upload" onPress={() => setPick(true)} />}>
    {pick && <Destination close={() => setPick(false)} />}
    <FlatList contentContainerStyle={{ paddingHorizontal: 20, paddingBottom: 20, gap: 12 }} data={rows.slice(0, limit)}
      keyExtractor={j => j.id} renderItem={({ item }) => <TransferCard job={item} queue={queue!} />}
      onEndReached={next} ListFooterComponent={<More onPress={next} />}
      ListEmptyComponent={<Empty icon="repeat" title="No transfers yet" detail="Choose files to upload, or open a file and tap Download." />} />
  </Screen>;
}
