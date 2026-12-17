import { useColorScheme } from "react-native";
import { paper, studio } from "../theme";

export function useTheme() {
  return useColorScheme() === "dark" ? studio : paper;
}
