import { defineConfig } from "astro/config";
import starlight from "@astrojs/starlight";

export default defineConfig({
  site: "https://flexibuckets.com",
  integrations: [starlight({
    title: "FlexiBuckets",
    sidebar: [
      { label: "Getting started", autogenerate: { directory: "docs/getting-started" } },
      { label: "Installation", autogenerate: { directory: "docs/installation" } },
      { label: "Configuration", autogenerate: { directory: "docs/configuration" } },
      { label: "Guides", autogenerate: { directory: "docs/guides" } },
      { label: "API", autogenerate: { directory: "docs/api" } },
    ],
  })],
});
