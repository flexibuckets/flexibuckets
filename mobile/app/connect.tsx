import * as Device from "expo-device";
import { Link, useLocalSearchParams } from "expo-router";
import { useEffect, useState } from "react";
import { Image, KeyboardAvoidingView, Platform, Pressable, ScrollView, StyleSheet, Text, TextInput, View } from "react-native";
import { ApiError, createClient } from "../src/api/client";
import { checkServerAddress } from "../src/domain/address";
import { useSession } from "../src/features/session-context";
import { useTheme } from "../src/features/use-theme";

type Confirmed = { origin: string; version: string; host: string };

export default function Connect() {
  const t = useTheme();
  const { signIn, notice, clearNotice } = useSession();
  const params = useLocalSearchParams<{ server?: string; code?: string }>();
  const [server, setServer] = useState("");
  const [code, setCode] = useState("");
  const [name, setName] = useState(Device.modelName ?? "Android phone");
  const [error, setError] = useState<string | null>(null);
  const [busy, setBusy] = useState(false);
  const [confirmed, setConfirmed] = useState<Confirmed | null>(null);

  useEffect(() => {
    if (params.server) setServer(params.server);
    if (params.code) setCode(params.code);
    setConfirmed(null);
  }, [params.server, params.code]);

  const onServerChange = (v: string) => {
    setServer(v);
    setConfirmed(null);
  };

  const check = checkServerAddress(server);
  const insecure = check.ok && check.insecure;

  async function onContinue() {
    setError(null);
    const c = checkServerAddress(server);
    if (!c.ok) return setError(c.error);
    if (!code.trim()) return setError("Enter the pairing code");
    setBusy(true);
    try {
      const h = await createClient(c.origin).health();
      setConfirmed({ origin: c.origin, version: h.version, host: new URL(c.origin).host });
    } catch {
      setError("Couldn't reach that server. Check the address and your network.");
    } finally {
      setBusy(false);
    }
  }

  async function onPair() {
    if (!confirmed) return;
    setError(null);
    setBusy(true);
    try {
      const res = await createClient(confirmed.origin).pair(code.trim(), name.trim() || "Android phone");
      await signIn(confirmed.origin, res.token);
    } catch (e) {
      setError(e instanceof ApiError ? e.message : "Couldn't reach that server. Check the address and your network.");
      setBusy(false);
    }
  }

  const input = [styles.input, { color: t.text, borderColor: t.line, backgroundColor: t.card }];
  const label = [styles.label, { color: t.text2 }];
  const primary = [styles.button, { backgroundColor: t.accent, opacity: busy ? 0.6 : 1 }];

  return (
    <KeyboardAvoidingView style={{ flex: 1, backgroundColor: t.bg }} behavior={Platform.OS === "ios" ? "padding" : undefined}>
      <ScrollView contentContainerStyle={styles.body} keyboardShouldPersistTaps="handled">
        <View style={{ padding: 22, backgroundColor: t.ink, borderRadius: 24, gap: 14, marginBottom: 10 }}>
          <Image source={require("../assets/favicon.png")} style={{ width: 42, height: 42 }} />
          <Text style={styles.title}>Connect to FlexiBuckets</Text>
          <Text style={{ color: "#DCE5F7", lineHeight: 20 }}>Open Settings → Devices on the web. Scan the QR code or enter your pairing details below.</Text>
          <Link href="/scan" asChild>
            <Pressable style={StyleSheet.flatten([styles.button, { backgroundColor: "#FFFFFF" }])}>
              <Text style={{ color: t.ink, fontWeight: "700" }}>Scan QR code</Text>
            </Pressable>
          </Link>
        </View>
        {notice ? (
          <Pressable onPress={clearNotice} style={[styles.banner, { backgroundColor: t.card, borderColor: t.line }]}>
            <Text style={{ color: t.text }}>{notice}</Text>
          </Pressable>
        ) : null}

        <Text style={label}>Server address</Text>
        <TextInput
          style={input}
          value={server}
          onChangeText={onServerChange}
          placeholder="files.example.com"
          placeholderTextColor={t.muted}
          autoCapitalize="none"
          autoCorrect={false}
          keyboardType="url"
        />
        {insecure ? (
          <Text style={{ color: t.danger }}>This connection isn't encrypted. Use it only on your home network.</Text>
        ) : null}

        <Text style={label}>Pairing code</Text>
        <TextInput
          style={input}
          value={code}
          onChangeText={(v) => {
            setCode(v);
            setConfirmed(null);
          }}
          autoCapitalize="characters"
          autoCorrect={false}
        />

        <Text style={label}>Device name</Text>
        <TextInput style={input} value={name} onChangeText={setName} maxLength={100} />

        {error ? <Text style={{ color: t.danger }}>{error}</Text> : null}

        {confirmed ? (
          <View style={{ gap: 12 }}>
            <Text style={{ color: t.text }}>
              FlexiBuckets {confirmed.version} at {confirmed.host}
            </Text>
            <Pressable style={primary} onPress={onPair} disabled={busy}>
              <Text style={{ color: t.onAccent, fontWeight: "600" }}>Pair</Text>
            </Pressable>
          </View>
        ) : (
          <Pressable style={primary} onPress={onContinue} disabled={busy}>
            <Text style={{ color: t.onAccent, fontWeight: "600" }}>Continue</Text>
          </Pressable>
        )}
      </ScrollView>
    </KeyboardAvoidingView>
  );
}

const styles = StyleSheet.create({
  body: { padding: 22, gap: 8, paddingTop: 52, paddingBottom: 60 },
  title: { fontSize: 25, fontWeight: "800", letterSpacing: -.9, color: "#FFFFFF" },
  label: { fontSize: 14, fontWeight: "600", marginTop: 8 },
  input: { borderWidth: 1, borderRadius: 14, paddingHorizontal: 14, paddingVertical: 12, fontSize: 16 },
  button: { alignItems: "center", paddingVertical: 14, borderRadius: 14, marginTop: 8 },
  banner: { borderWidth: 1, borderRadius: 10, padding: 12 },
});
