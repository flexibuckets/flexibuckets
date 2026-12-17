import Feather from "@expo/vector-icons/Feather";
import { useRouter } from "expo-router";
import { useState, type ComponentProps, type ReactNode } from "react";
import { ActivityIndicator, Image, Pressable, View } from "react-native";
import { Text } from "./text";
import { useSafeAreaInsets } from "react-native-safe-area-context";
import { useTheme } from "./use-theme";
import { card, font, radius, tint as tintOf, type Tint } from "../theme";
import { useQueue } from "./queue-context";

export type Icon = ComponentProps<typeof Feather>["name"];
export const PAGE = 40;

/** A tinted icon square, like the web's file and folder icons. Without a tint it is neutral. */
export function Badge({ icon, tint, size = 44 }: { icon: Icon; tint?: Tint; size?: number }) {
  const t = useTheme();
  const c = tint ? tintOf(t, tint) : { fg: t.text2, bg: t.hover };
  return <View style={{ width: size, height: size, borderRadius: radius.field, alignItems: "center",
    justifyContent: "center", backgroundColor: c.bg }}>
    <Feather name={icon} color={c.fg} size={Math.round(size * .45)} />
  </View>;
}

export function Button({ label, icon, onPress, secondary, disabled, danger }: {
  label: string; icon?: Icon; onPress: () => void; secondary?: boolean; disabled?: boolean; danger?: boolean;
}) {
  const t = useTheme();
  // Same variants as the web's Button: primary, secondary (outlined card) and danger.
  const color = secondary ? t.text : t.onAccent;
  return <Pressable accessibilityRole="button" accessibilityLabel={label} disabled={disabled} onPress={onPress}
    style={({ pressed }) => ({ paddingHorizontal: 18, minHeight: 44, borderRadius: radius.field,
      flexDirection: "row", alignItems: "center", justifyContent: "center", gap: 8,
      borderWidth: secondary ? 1 : 0, borderColor: t.line,
      backgroundColor: danger ? t.danger : secondary ? (pressed ? t.hover : t.card) : t.accent,
      opacity: disabled ? .5 : pressed && !secondary ? .9 : 1 })}>
    {icon && <Feather name={icon} size={17} color={color} />}
    <Text style={{ color, fontWeight: "700", fontSize: 14, flexShrink: 1 }}>{label}</Text>
  </Pressable>;
}

export function IconButton({ icon, label, onPress }: { icon: Icon; label: string; onPress: () => void }) {
  const t = useTheme();
  return <Pressable accessibilityRole="button" accessibilityLabel={label} onPress={onPress}
    style={({ pressed }) => ({ width: 40, height: 40, borderRadius: radius.ctl, alignItems: "center", justifyContent: "center",
      backgroundColor: pressed ? t.hover : t.card, borderWidth: 1, borderColor: t.line })}>
    <Feather name={icon} color={t.text2} size={19} />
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
  // Styled like the web sidebar: the current item is a raised card with an accent icon.
  return <View style={{ backgroundColor: t.side, borderTopWidth: 1, borderColor: t.line, paddingHorizontal: 12,
    paddingTop: 8, paddingBottom: Math.max(9, safe.bottom), flexDirection: "row", gap: 6 }}>
    {tabs.map(([name, icon, route]) => {
      const selected = name === tab;
      return <Pressable key={name} accessibilityRole="tab" accessibilityState={{ selected }}
        onPress={() => { if (!selected) router.navigate(route); }}
        style={{ flex: 1, alignItems: "center", gap: 3, paddingVertical: 7, borderRadius: radius.ctl,
          ...(selected ? card(t) : { borderWidth: 1, borderColor: "transparent" }), ...(selected ? { borderRadius: radius.ctl } : {}) }}>
        <View>
          <Feather name={icon} size={20} color={selected ? t.accent : t.muted} />
          {name === "Transfers" && count > 0 && <Text style={{ position: "absolute", right: -14, top: -6, color: t.onAccent,
            backgroundColor: t.accent, fontSize: 11, fontWeight: "700", paddingHorizontal: 5, borderRadius: 9, overflow: "hidden" }}>{count}</Text>}
        </View>
        <Text style={{ color: selected ? t.text : t.muted, fontWeight: selected ? "700" : "600", fontSize: 12 }}>{name}</Text>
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
        <Text style={back ? { flex: 1, fontFamily: font.serif, fontSize: 22, color: t.text }
          : { flex: 1, fontWeight: "800", fontSize: 17, color: t.text }} numberOfLines={1}>
          {back ? title : "FlexiBuckets"}
        </Text>
        {back ? action : <IconButton icon="settings" label="Settings" onPress={() => router.push("/settings")} />}
      </View>
      {!back && <View style={{ flexDirection: "row", alignItems: "center", gap: 8 }}>
        <Text style={{ color: t.text, fontFamily: font.serif, fontSize: 30, flex: 1 }}>{title}</Text>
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
    <Badge icon={icon} tint={1} size={48} />
    <Text style={{ fontFamily: font.serif, color: t.text, fontSize: 19, textAlign: "center" }}>{title}</Text>
    <Text style={{ color: t.muted, fontSize: 14, lineHeight: 21, textAlign: "center" }}>{detail}</Text>
  </View>;
}

export function Panel({ children }: { children: ReactNode }) {
  const t = useTheme();
  return <View style={{ padding: 18, gap: 14, ...card(t) }}>{children}</View>;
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
