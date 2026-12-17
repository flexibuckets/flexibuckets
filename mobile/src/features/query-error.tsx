import { Pressable, Text, View } from "react-native";
import { ApiError } from "../api/client";
import { useTheme } from "./use-theme";

export const READ_OFF_ERROR = "Reading is turned off for this device";
export const READ_OFF_COPY =
  'Browsing is off for this device. Turn on "Allow browsing from this device" in Settings → Devices on the web.';

export function isReadOff(e: unknown): boolean {
  return e instanceof ApiError && e.status === 403 && e.message === READ_OFF_ERROR;
}

export const OUTDATED_COPY =
  "This server needs updating before you can browse from your phone. Update FlexiBuckets on the server, then tap Retry.";

/** The server answered with its generic missing-route 404, so it has no phone browsing yet. */
export function isOutdatedServer(e: unknown): boolean {
  return e instanceof ApiError && e.status === 404 && e.message === "Not found";
}

/** Shows the read-off or update instructions, or the error message, with a Retry button. */
export function QueryError({ error, onRetry }: { error: unknown; onRetry: () => void }) {
  const t = useTheme();
  const message = isReadOff(error)
    ? READ_OFF_COPY
    : isOutdatedServer(error)
      ? OUTDATED_COPY
      : error instanceof Error
        ? error.message
        : "Something went wrong";
  return (
    <View style={{ padding: 24, gap: 16, alignItems: "center" }}>
      <Text style={{ color: t.text, fontSize: 16, textAlign: "center" }}>{message}</Text>
      <Pressable
        accessibilityRole="button"
        onPress={onRetry}
        style={{ backgroundColor: t.accent, paddingHorizontal: 20, paddingVertical: 12, borderRadius: 10 }}
      >
        <Text style={{ color: t.onAccent, fontWeight: "600" }}>Retry</Text>
      </Pressable>
    </View>
  );
}
