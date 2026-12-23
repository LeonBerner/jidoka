import { relative, resolve, sep } from "node:path";
import { fileURLToPath } from "node:url";
import { repository } from "../links.js";
import { readPages } from "./guides.js";
import { mainGuides } from "./main-guides.js";
import { splits } from "./split.js";

/** Loads the guides from the Markdown files of the repository. No file of a guide is in site/. */
export function guidesLoader() {
  return {
    name: "guides",
    async load({ store, parseData, config, watcher, logger }) {
      const root = resolve(fileURLToPath(config.root), "..");
      const base = `${config.base.replace(/\/$/, "")}/`;

      const load = async () => {
        const pages = readPages({ root, base, repository, splits, mainGuides });
        store.clear();
        for (const { id, html, headings, ...page } of pages) {
          const editUrl = `${repository}/edit/main/${page.file}`;
          store.set({
            id,
            data: await parseData({ id, data: { ...page, editUrl } }),
            rendered: { html, metadata: { headings } },
          });
        }
      };
      await load();

      const reload = async (path) => {
        const file = relative(root, path).split(sep).join("/");
        if (!/^(docs\/.+|[^/]+)\.md$/.test(file)) return;
        await load().catch((error) => logger.error(error.message));
      };
      watcher?.add([resolve(root, "docs"), ...["ARCHITECTURE", "SECURITY", "VISION", "GLOSSARY"].map((name) => resolve(root, `${name}.md`))]);
      for (const event of ["add", "change", "unlink"]) watcher?.on(event, reload);
    },
  };
}
