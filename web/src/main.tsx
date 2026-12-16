import { StrictMode, useSyncExternalStore } from "react";
import { createRoot } from "react-dom/client";
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { RouterProvider } from "@tanstack/react-router";
import { Toaster } from "sonner";

import "./styles.css";
import { ApiError, setUnauthorizedHandler } from "./api/client";
import { applyTheme, getTheme } from "./lib/theme";
import { createAppRouter, handleUnauthorized } from "./routes";

applyTheme(getTheme());

const queryClient = new QueryClient({
  defaultOptions: {
    queries: { retry: (n, e) => !(e instanceof ApiError && e.status < 500) && n < 2 },
  },
});
const router = createAppRouter(queryClient);

setUnauthorizedHandler(() => handleUnauthorized(queryClient, router));

function subscribeTheme(cb: () => void) {
  const obs = new MutationObserver(cb);
  obs.observe(document.documentElement, { attributes: true, attributeFilter: ["data-theme"] });
  return () => obs.disconnect();
}

function ThemedToaster() {
  const theme = useSyncExternalStore(subscribeTheme, () => document.documentElement.dataset.theme);
  return <Toaster theme={theme === "studio" ? "dark" : "light"} />;
}

createRoot(document.getElementById("root")!).render(
  <StrictMode>
    <QueryClientProvider client={queryClient}>
      <RouterProvider router={router} />
      <ThemedToaster />
    </QueryClientProvider>
  </StrictMode>,
);
