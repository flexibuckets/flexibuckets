import { defineCollection } from "astro:content";
import { glob } from "astro/loaders";
import { docsSchema } from "@astrojs/starlight/schema";

const docs = defineCollection({
  loader: glob({
    pattern: "**/*.{md,mdx}",
    base: "../content/docs",
    generateId: ({ entry }) => entry === "404.mdx" ? "404" : entry === "index.mdx" ? "docs" : `docs/${entry.replace(/\.(md|mdx)$/, "")}`,
  }),
  schema: docsSchema(),
});

export const collections = { docs };
