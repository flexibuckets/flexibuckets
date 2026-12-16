import { useCallback, useState } from "react";

export type Theme = "paper" | "studio";

const KEY = "fb-theme";

export function getTheme(): Theme {
  try {
    const stored = localStorage.getItem(KEY);
    if (stored === "paper" || stored === "studio") return stored;
  } catch {
    // storage unavailable: fall through to the system preference
  }
  const dark =
    typeof window.matchMedia === "function" &&
    window.matchMedia("(prefers-color-scheme: dark)").matches;
  return dark ? "studio" : "paper";
}

export function applyTheme(t: Theme): void {
  document.documentElement.dataset.theme = t;
}

export function setTheme(t: Theme): void {
  try {
    localStorage.setItem(KEY, t);
  } catch {
    // ignore: the choice still applies for this page view
  }
  applyTheme(t);
}

export function useTheme(): [Theme, (t: Theme) => void] {
  const [theme, setState] = useState<Theme>(getTheme);
  const set = useCallback((t: Theme) => {
    setTheme(t);
    setState(t);
  }, []);
  return [theme, set];
}
