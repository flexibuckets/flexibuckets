import type { ComponentProps } from "react";
import { Text as RNText, TextInput as RNTextInput, StyleSheet, type TextProps, type TextStyle } from "react-native";
import { sansFor } from "../theme";

// Custom fonts on Android need one family per weight, so turn fontWeight into the matching file.
function withFont(style: TextProps["style"]): TextStyle {
  const s: TextStyle = StyleSheet.flatten(style) ?? {};
  if (s.fontFamily) return s;
  return { ...s, fontFamily: sansFor(s.fontWeight), fontWeight: "normal" };
}

export function Text({ style, ...props }: TextProps) {
  return <RNText {...props} style={withFont(style)} />;
}

// React 19 passes ref as an ordinary prop, so it travels in props.
export function TextInput({ style, ...props }: ComponentProps<typeof RNTextInput>) {
  return <RNTextInput {...props} style={withFont(style)} />;
}
