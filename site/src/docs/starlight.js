import { posix } from "node:path";
import { fileURLToPath } from "node:url";
import starlight from "@astrojs/starlight";
import { readGroups } from "./guides.js";

const root = fileURLToPath(new URL("../../..", import.meta.url));
const ours = (path) => fileURLToPath(new URL(path, import.meta.url));
const component = (name) => `./src/components/docs/${name}.astro`;

/** Starlight, with the sidebar from docs/README.md and without the parts that the rules of the site forbid. */
export function docs() {
  return starlight({
    title: "Jidoka",
    disable404Route: true,
    pagefind: false,
    // It colours code with inline styles, which the policy blocks. Only a job state has colour.
    expressiveCode: false,
    customCss: [
      ours("../../../docs/design-system/tokens.css"),
      ours("../styles/scale.css"),
      "@fontsource-variable/geist",
      "@fontsource-variable/geist-mono",
      ours("./docs.css"),
    ],
    components: {
      EditLink: component("EditLink"),
      Head: component("Head"),
      LanguageSelect: component("Nothing"),
      MarkdownContent: component("MarkdownContent"),
      PageTitle: component("PageTitle"),
      // #629 adds the search. The one of Starlight writes its results as HTML.
      Search: component("Nothing"),
      Sidebar: component("Sidebar"),
      // The theme follows the system, and the site keeps nothing in the browser.
      ThemeProvider: component("Nothing"),
      ThemeSelect: component("Nothing"),
    },
    routeMiddleware: "./src/docs/route.js",
    sidebar: readGroups(root).map(({ label, guides }) => ({
      label,
      items: guides.map((guide) => ({ label: guide.label, link: `/${guide.id}/` })),
    })),
  });
}

const replacements = new Map([
  // These two set a style attribute on each element, which the policy blocks.
  ["user-components/Icon.astro", ours("../components/docs/Icon.astro")],
  ["components-internals/TableOfContents/TableOfContentsList.astro", ours("../components/docs/TableOfContentsList.astro")],
  // This one writes the state of the sidebar to the storage of the browser.
  ["components-internals/SidebarPersistState", ours("./nothing.js")],
]);

/** Replaces the internal files of Starlight that its `components` option cannot replace. */
export function starlightReplacements() {
  return {
    name: "starlight-replacements",
    enforce: "pre",
    resolveId(source, importer) {
      const [, directory] = importer?.replaceAll("\\", "/").match(/\/@astrojs\/starlight\/dist\/(.*)$/) ?? [];
      if (!directory || !source.startsWith(".")) return undefined;
      const [path] = posix.join(posix.dirname(directory), source).split("?");
      return replacements.get(path);
    },
  };
}
