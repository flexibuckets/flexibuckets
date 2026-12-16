import { defineConfig } from "astro/config";
import starlight from "@astrojs/starlight";
import { fileURLToPath } from "node:url";
import { assertDocsDir, sidebarFromMeta } from "./sidebar.mjs";

const docsDir = fileURLToPath(new URL("../content/docs", import.meta.url));
assertDocsDir(docsDir);

export default defineConfig({
  site: "https://flexibuckets.com",
  integrations: [starlight({
    title: "FlexiBuckets",
    sidebar: sidebarFromMeta(docsDir),
  })],
});
