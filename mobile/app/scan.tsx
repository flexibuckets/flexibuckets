import { CameraView, useCameraPermissions } from "expo-camera";
import { router } from "expo-router";
import { useRef } from "react";
import { Pressable, StyleSheet, View } from "react-native";
import { Text } from "../src/features/text";
import { parsePairLink } from "../src/domain/pair-link";
import { useTheme } from "../src/features/use-theme";

export default function Scan() {
  const t = useTheme();
  const [permission, requestPermission] = useCameraPermissions();
  const done = useRef(false);

  const onScanned = ({ data }: { data: string }) => {
    if (done.current) return;
    const parsed = parsePairLink(data);
    if (!parsed) return;
    done.current = true;
    router.replace({ pathname: "/connect", params: parsed });
  };

  if (!permission) return <View style={{ flex: 1, backgroundColor: t.bg }} />;
  if (!permission.granted) {
    return (
      <View style={[styles.center, { backgroundColor: t.bg }]}>
        <Text style={[styles.text, { color: t.text }]}>Camera access is needed to scan the pairing QR code.</Text>
        <Pressable onPress={requestPermission} style={[styles.button, { backgroundColor: t.accent }]}>
          <Text style={{ color: t.onAccent, fontWeight: "600" }}>Allow camera</Text>
        </Pressable>
        <Pressable onPress={() => router.back()} style={styles.link}>
          <Text style={{ color: t.text2 }}>Enter the code instead</Text>
        </Pressable>
      </View>
    );
  }
  return (
    <View style={{ flex: 1, backgroundColor: "#000" }}>
      <CameraView
        style={StyleSheet.absoluteFill}
        facing="back"
        barcodeScannerSettings={{ barcodeTypes: ["qr"] }}
        onBarcodeScanned={onScanned}
      />
      <Pressable onPress={() => router.back()} style={[styles.cancel, { backgroundColor: t.card }]}>
        <Text style={{ color: t.text }}>Cancel</Text>
      </Pressable>
    </View>
  );
}

const styles = StyleSheet.create({
  center: { flex: 1, alignItems: "center", justifyContent: "center", padding: 24, gap: 16 },
  text: { fontSize: 16, textAlign: "center" },
  button: { paddingHorizontal: 20, paddingVertical: 12, borderRadius: 10 },
  link: { padding: 8 },
  cancel: { position: "absolute", bottom: 48, alignSelf: "center", paddingHorizontal: 24, paddingVertical: 12, borderRadius: 24 },
});
