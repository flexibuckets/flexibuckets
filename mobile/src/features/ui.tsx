import Feather from "@expo/vector-icons/Feather";
import { useRouter } from "expo-router";
import { useState, type ComponentProps, type ReactNode } from "react";
import { ActivityIndicator, Image, Pressable, Text, View } from "react-native";
import { useSafeAreaInsets } from "react-native-safe-area-context";
import { useTheme } from "./use-theme";
import { useQueue } from "./queue-context";

export type Icon = ComponentProps<typeof Feather>["name"];
export const PAGE = 40;

export function Badge({ icon, color, size = 44 }: { icon: Icon; color: string; size?: number }) {
  return <View style={{ width: size, height: size, borderRadius: size * .32, alignItems: "center",
    justifyContent: "center", backgroundColor: color + "19" }}>
    <Feather name={icon} color={color} size={size * .48} />
  </View>;
}

export function Button({ label, icon, onPress, secondary, disabled, danger }: {
  label: string; icon?: Icon; onPress: () => void; secondary?: boolean; disabled?: boolean; danger?: boolean;
}) {
  const t = useTheme();
  const color = danger ? t.danger : secondary ? t.text : t.onAccent;
  return <Pressable accessibilityRole="button" accessibilityLabel={label} disabled={disabled} onPress={onPress}
    style={({ pressed }) => ({ paddingHorizontal: 16, paddingVertical: 12, minHeight: 46, borderRadius: 14,
      flexDirection: "row", alignItems: "center", justifyContent: "center", gap: 8,
      backgroundColor: secondary || danger ? t.hover : t.accent, opacity: disabled ? .45 : pressed ? .75 : 1 })}>
    {icon && <Feather name={icon} size={18} color={color} />}
    <Text style={{ color, fontWeight: "700", fontSize: 15, flexShrink: 1 }}>{label}</Text>
  </Pressable>;
}

export function IconButton({ icon, label, onPress }: { icon: Icon; label: string; onPress: () => void }) {
  const t = useTheme();
  return <Pressable accessibilityRole="button" accessibilityLabel={label} onPress={onPress}
    style={({ pressed }) => ({ width: 44, height: 44, borderRadius: 15, alignItems: "center", justifyContent: "center",
      backgroundColor: pressed ? t.track : t.card, borderWidth: 1, borderColor: t.line })}>
    <Feather name={icon} color={t.text} size={20} />
  </Pressable>;
}

const tabs = [
  ["Files", "folder", "/"], ["Transfers", "repeat", "/transfers"], ["Backups", "cloud", "/backups"],
] as const;

function Dock({ tab }: { tab: string }) {
  const t = useTheme();
  const router = useRouter();
  const queue = useQueue();
  const count = queue?.pending ?? 0;
  const safe = useSafeAreaInsets();
  return <View style={{ backgroundColor: t.card, borderTopWidth: 1, borderColor: t.line, paddingHorizontal: 16,
    paddingTop: 8, paddingBottom: Math.max(9, safe.bottom), flexDirection: "row" }}>
    {tabs.map(([name, icon, route]) => {
      const selected = name === tab;
      const color = selected ? t.accent : t.muted;
      return <Pressable key={name} accessibilityRole="tab" accessibilityState={{ selected }}
        onPress={() => { if (!selected) router.navigate(route); }}
        style={{ flex: 1, alignItems: "center", gap: 4 }}>
        <View style={{ paddingHorizontal: 21, paddingVertical: 5, backgroundColor: selected ? t.side : "transparent", borderRadius: 18 }}>
          <Feather name={icon} size={21} color={color} />
          {name === "Transfers" && count > 0 && <Text style={{ position: "absolute", right: 0, top: 0, color: t.onAccent,
            backgroundColor: t.accent, fontSize: 11, paddingHorizontal: 5, borderRadius: 10 }}>{count}</Text>}
        </View>
        <Text style={{ color, fontWeight: selected ? "700" : "500", fontSize: 12 }}>{name}</Text>
      </Pressable>;
    })}
  </View>;
}

export function Screen({ title, tab, back, action, children }: {
  title: string; tab?: string; back?: boolean; action?: ReactNode; children: ReactNode;
}) {
  const t = useTheme();
  const safe = useSafeAreaInsets();
  const router = useRouter();
  return <View style={{ flex: 1, backgroundColor: t.bg, paddingTop: safe.top, paddingBottom: tab ? 0 : safe.bottom }}>
    <View style={{ padding: 20, gap: 20 }}>
      <View style={{ flexDirection: "row", gap: 10, alignItems: "center" }}>
        {back ? <IconButton icon="arrow-left" label="Back" onPress={() => router.canGoBack() ? router.back() : router.replace("/")} />
          : <Image source={require("../../assets/favicon.png")} style={{ width: 30, height: 30 }} />}
        <Text style={{ flex: 1, fontWeight: "700", fontSize: back ? 20 : 18, color: t.text, letterSpacing: -.5 }} numberOfLines={1}>
          {back ? title : "FlexiBuckets"}
        </Text>
        {back ? action : <IconButton icon="settings" label="Settings" onPress={() => router.push("/settings")} />}
      </View>
      {!back && <View style={{ flexDirection: "row", alignItems: "center", gap: 8 }}>
        <Text style={{ color: t.text, fontWeight: "800", fontSize: 32, letterSpacing: -1.2, flex: 1 }}>{title}</Text>
        {action}
      </View>}
    </View>
    <View style={{ flex: 1 }}>{children}</View>
    {tab && <Dock tab={tab} />}
  </View>;
}

export function Empty({ icon, title, detail }: { icon: Icon; title: string; detail: string }) {
  const t = useTheme();
  return <View style={{ alignItems: "center", paddingVertical: 44, paddingHorizontal: 24, gap: 12 }}>
    <Badge icon={icon} color={t.accent} size={66} />
    <Text style={{ fontWeight: "700", color: t.text, fontSize: 19, textAlign: "center" }}>{title}</Text>
    <Text style={{ color: t.muted, fontSize: 15, lineHeight: 22, textAlign: "center" }}>{detail}</Text>
  </View>;
}

export function Panel({ children }: { children: ReactNode }) {
  const t = useTheme();
  return <View style={{ padding: 17, backgroundColor: t.card, borderColor: t.line, borderWidth: 1, borderRadius: 20, gap: 14 }}>{children}</View>;
}

export function usePage<T>(items: T[]) {
  const [limit, setLimit] = useState(PAGE);
  return { data: items.slice(0, limit), more: limit < items.length, next: () => setLimit(limit + PAGE) };
}

export function More({ busy, onPress }: { busy?: boolean; onPress?: () => void }) {
  const t = useTheme();
  if (busy) return <ActivityIndicator style={{ margin: 16 }} color={t.accent} />;
  if (!onPress) return null;
  return <View style={{ paddingVertical: 12 }}><Button label="Load more" icon="chevron-down" secondary onPress={onPress} /></View>;
}
