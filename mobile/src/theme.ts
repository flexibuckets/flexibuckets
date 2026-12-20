// Mirrors web/src/styles.css: Paper (light) and Studio (dark) use the same tokens as the web app.
export const paper = {
  bg: "#FBF8F3", side: "#F3EDE3", card: "#FFFFFF", line: "#EFE7DA", line2: "#F6F1E9",
  text: "#2B2622", text2: "#5C534B", muted: "#8A7F74", accent: "#C8553D", onAccent: "#FFFFFF",
  track: "#E6DCCD", hover: "#F6F1E9", danger: "#B42318",
  // Tinted icon pairs, as on the web: t1 terracotta, t2 green, t3 blue, t4 amber.
  t1: "#B4432C", t1b: "#FDE7DF", t2: "#3F6B33", t2b: "#E3EEDF",
  t3: "#3A5590", t3b: "#E2E8F5", t4: "#8A6410", t4b: "#FBF0D2",
  shadow: true,
};

export const studio: typeof paper = {
  bg: "#0B0B0C", side: "#0F0F11", card: "#141416", line: "#232327", line2: "#1B1B1E",
  text: "#EDEDED", text2: "#A1A1A6", muted: "#7C7C82", accent: "#A3E635", onAccent: "#0B0B0C",
  track: "#232327", hover: "#1C1C1F", danger: "#F97066",
  t1: "#F0A58F", t1b: "#2A1A14", t2: "#A3E635", t2b: "#1A2E05",
  t3: "#8FB3F0", t3b: "#16202E", t4: "#E9C46A", t4b: "#2B2410",
  shadow: false,
};

export type Theme = typeof paper;
export type Tint = 1 | 2 | 3 | 4;
export const tint = (t: Theme, n: Tint) => ({ fg: t[`t${n}`], bg: t[`t${n}b`] });

// The web's --radius-ctl, --radius-field and --radius-card.
export const radius = { ctl: 10, field: 12, card: 16 };

// Fraunces for headings, Nunito Sans for everything else, as on the web.
export const font = {
  serif: "Fraunces_500Medium",
  regular: "NunitoSans_400Regular",
  semibold: "NunitoSans_600SemiBold",
  bold: "NunitoSans_700Bold",
  extrabold: "NunitoSans_800ExtraBold",
};

/** Android can't synthesize weights for custom fonts, so each weight maps to its own file. */
export function sansFor(weight?: string | number): string {
  const w = Number(weight === "bold" ? 700 : weight ?? 400);
  return w >= 800 ? font.extrabold : w >= 700 ? font.bold : w >= 600 ? font.semibold : font.regular;
}

export const card = (t: Theme) => ({
  backgroundColor: t.card, borderColor: t.line, borderWidth: 1, borderRadius: radius.card,
  ...(t.shadow ? { shadowColor: "#3C2814", shadowOpacity: 0.06, shadowRadius: 12, shadowOffset: { width: 0, height: 4 }, elevation: 1 } : {}),
});
