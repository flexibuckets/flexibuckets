import { Redirect } from "expo-router";
import { View } from "react-native";
import { useSession } from "../src/features/session-context";
import { useTheme } from "../src/features/use-theme";

/** Entry route: shows a blank themed screen while the session loads, then routes by session. */
export default function Index() {
  const { session, ready } = useSession();
  const t = useTheme();
  if (!ready) return <View style={{ flex: 1, backgroundColor: t.bg }} />;
  return <Redirect href={session ? "/buckets" : "/connect"} />;
}
