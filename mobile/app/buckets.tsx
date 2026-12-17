import { Text, View } from "react-native";
import { useTheme } from "../src/features/use-theme";

// Placeholder; replaced by the real bucket list in Task 6.
export default function Buckets() {
  const t = useTheme();
  return (
    <View style={{ flex: 1, alignItems: "center", justifyContent: "center", backgroundColor: t.bg }}>
      <Text style={{ color: t.text }}>Buckets</Text>
    </View>
  );
}
