import { configDefaults, defineConfig } from "vitest/config";
import react from "@vitejs/plugin-react";
import tailwindcss from "@tailwindcss/vite";
import { fileURLToPath } from "node:url";

const target = "http://localhost:3000";

export default defineConfig({
  plugins: [react(), tailwindcss()],
  resolve: { alias: { "@": fileURLToPath(new URL("./src", import.meta.url)) } },
  // An inline (empty) config stops Vite from picking up the repo-root postcss.config.mjs (v1, Tailwind 3).
  css: { postcss: {} },
  build: {
    // font-src is 'self' in the CSP, so fonts must never be inlined as data: URIs.
    assetsInlineLimit: (file: string) => (/\.(woff2?|ttf|otf)$/.test(file) ? false : undefined),
    outDir: "../server/web/ui/dist", emptyOutDir: true },
  server: {
    proxy: {
      "/api": {
        target,
        changeOrigin: true,
        configure: (proxy) => {
          // The server checks Origin on unsafe requests; make it match the target.
          proxy.on("proxyReq", (proxyReq) => {
            proxyReq.setHeader("origin", target);
          });
        },
      },
    },
  },
  test: {
    environment: "jsdom",
    setupFiles: "src/test/setup.ts",
    globals: true,
    exclude: [...configDefaults.exclude, "e2e/**"],
    css: false,
  },
});
