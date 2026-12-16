// Builds the Starlight sidebar from content/docs/**/meta.json.
//
// Starlight's `autogenerate` matches pages by their file path relative to
// src/content/docs. Our pages live outside the site in ../content/docs, so
// autogenerate finds nothing and every group renders empty. Listing the
// slugs explicitly avoids that and keeps the page order set in meta.json.
import { existsSync, readdirSync, readFileSync } from "node:fs";
import { join } from "node:path";

const read = (file) => JSON.parse(readFileSync(file, "utf8"));

/**
 * @param {string} docsDir absolute path to content/docs
 * @returns {import("@astrojs/starlight/types").StarlightUserConfig["sidebar"]}
 */
export function sidebarFromMeta(docsDir) {
  const root = read(join(docsDir, "meta.json"));
  return root.pages.map((section) => {
    const dir = join(docsDir, section);
    const meta = read(join(dir, "meta.json"));
    const files = readdirSync(dir).filter((f) => /\.mdx?$/.test(f)).map((f) => f.replace(/\.mdx?$/, ""));
    for (const page of meta.pages) {
      if (!files.includes(page)) throw new Error(`content/docs/${section}/meta.json lists "${page}", but there is no ${page}.mdx`);
    }
    // Pages missing from meta.json still appear, after the listed ones, so a
    // new page is never silently left out of the sidebar.
    const extra = files.filter((f) => !meta.pages.includes(f)).sort();
    return {
      label: meta.title,
      items: [...meta.pages, ...extra].map((page) => `docs/${section}/${page}`),
    };
  });
}

export function assertDocsDir(docsDir) {
  if (!existsSync(join(docsDir, "meta.json"))) throw new Error(`Docs not found at ${docsDir}`);
}
