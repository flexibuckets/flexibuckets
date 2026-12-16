import { StrictMode } from "react";
import { createRoot } from "react-dom/client";

import "./styles.css";
import { applyTheme, getTheme } from "./lib/theme";
import { Logo } from "./components/ui/logo";

applyTheme(getTheme());

createRoot(document.getElementById("root")!).render(
  <StrictMode>
    <div className="grid min-h-screen place-items-center">
      <Logo />
    </div>
  </StrictMode>,
);
