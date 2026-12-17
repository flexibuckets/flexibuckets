import * as Device from "expo-device";
import { Link, useLocalSearchParams } from "expo-router";
import { useEffect, useState } from "react";
import { Image, KeyboardAvoidingView, Platform, Pressable, ScrollView, StyleSheet, View } from "react-native";
import { Text, TextInput } from "../src/features/text";
import Feather from "@expo/vector-icons/Feather";
import { card, font, radius, studio } from "../src/theme";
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

  const input = [styles.input, { color: t.text, borderColor: t.line, backgroundColor: t.bg }];
  const label = [styles.label, { color: t.text2 }];
  const primary = [styles.button, { backgroundColor: t.accent, opacity: busy ? 0.6 : 1 }];
  const dark = t === studio;

  return (
    <KeyboardAvoidingView style={{ flex: 1, backgroundColor: t.bg }} behavior={Platform.OS === "ios" ? "padding" : undefined}>
      <ScrollView contentContainerStyle={styles.body} keyboardShouldPersistTaps="handled">
        {/* Laid out like the web sign-in page: the logo above a card with a serif heading. */}
        <Image source={dark ? require("../assets/logo-dark.png") : require("../assets/logo.png")}
          accessibilityLabel="FlexiBuckets" resizeMode="contain" style={{ height: 44, width: 113, alignSelf: "center", marginBottom: 18 }} />
        <View style={{ ...card(t), padding: 22, gap: 8 }}>
        <Text style={[styles.title, { color: t.text }]}>Connect your phone</Text>
        <Text style={{ color: t.text2, fontSize: 14, lineHeight: 20 }}>On the web, open Settings → Devices and generate a pairing code with Full app access on. Then scan its QR code, or enter the details below.</Text>
          <Link href="/scan" asChild>
            <Pressable style={StyleSheet.flatten([styles.button, { backgroundColor: t.accent, flexDirection: "row", gap: 8, justifyContent: "center" }])}>
              <Feather name="camera" size={17} color={t.onAccent} />
              <Text style={{ color: t.onAccent, fontWeight: "700" }}>Scan QR code</Text>
            </Pressable>
          </Link>
          <View style={{ flexDirection: "row", alignItems: "center", gap: 10, marginVertical: 10 }}>
            <View style={{ flex: 1, height: 1, backgroundColor: t.line }} />
            <Text style={{ color: t.muted, fontSize: 13 }}>or enter the code</Text>
            <View style={{ flex: 1, height: 1, backgroundColor: t.line }} />
          </View>
        {notice ? (
          <Pressable onPress={clearNotice} style={[styles.banner, { backgroundColor: t.t1b, borderColor: t.t1b }]}>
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
              <Text style={{ color: t.onAccent, fontWeight: "700" }}>Pair</Text>
            </Pressable>
          </View>
        ) : (
          <Pressable style={primary} onPress={onContinue} disabled={busy}>
            <Text style={{ color: t.onAccent, fontWeight: "700" }}>Continue</Text>
          </Pressable>
        )}
        </View>
      </ScrollView>
    </KeyboardAvoidingView>
  );
}

const styles = StyleSheet.create({
  body: { padding: 20, gap: 8, paddingTop: 56, paddingBottom: 60 },
  title: { fontSize: 28, fontFamily: font.serif },
  label: { fontSize: 14, fontWeight: "700", marginTop: 8 },
  input: { borderWidth: 1, borderRadius: radius.field, paddingHorizontal: 14, paddingVertical: 11, fontSize: 15 },
  button: { alignItems: "center", minHeight: 44, justifyContent: "center", borderRadius: radius.field, marginTop: 8 },
  banner: { borderWidth: 1, borderRadius: radius.ctl, padding: 12 },
});
