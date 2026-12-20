import { View } from "react-native";
import { useSession } from "../src/features/session-context";
import { useTheme } from "../src/features/use-theme";
import Buckets from "./buckets";
import Connect from "./connect";

// Protected screens fall back here on sign-in or revocation. Rendering the
// destination directly avoids a second navigation during the native stack reset.
export default function Index() {
  const { session, ready } = useSession();
  const t = useTheme();
  if (!ready) return <View style={{ flex: 1, backgroundColor: t.bg }} />;
  return session ? <Buckets /> : <Connect />;
}
