import assert from "node:assert/strict";
import { mkdirSync, mkdtempSync, rmSync, writeFileSync } from "node:fs";
import { tmpdir } from "node:os";
import { dirname, join } from "node:path";
import { after, test } from "node:test";
import { fileURLToPath } from "node:url";
import { drawDiagram } from "./diagram.js";
import { readGroups, readPages } from "./guides.js";
import { mainGuides } from "./main-guides.js";
import { splits } from "./split.js";

const repository = "https://code.test/jidoka";
const scratch = mkdtempSync(join(tmpdir(), "jidoka-guides-"));
after(() => rmSync(scratch, { recursive: true, force: true }));

const INDEX = `# Documentation

## Run it

| Page | Use it to |
| --- | --- |
| [Long](long.md) | Read a long guide |
| [Short](short.md) | Read a short guide |

## Understand it

| Page | Use it to |
| --- | --- |
| [Security](../SECURITY.md) | See what is safe |

## Work on Jidoka

| Page | Use it to |
| --- | --- |
| [Development](development.md) | Build it |
`;

const LONG = `# The long guide

First.

## Do a task

See [the fields](#fields) and [the reason](#why).

## Reference

### Fields

None.

#### Rare fields

## How it works

### Why

Because.

## Limits

### One limit
`;

const FILES = {
  "docs/README.md": INDEX,
  "docs/long.md": LONG,
  "docs/short.md": "# Short\n\nText.\n",
  "docs/development.md": "# Development\n\n## Tests\n",
  "docs/adr/0001-a-decision.md": "# A decision\n",
  "SECURITY.md": "# Security\n\nText.\n",
  "examples/pipelines/one.yaml": "steps: []\n",
};
const MAIN_GUIDES = ["docs/long.md", "SECURITY.md"];
const SPLITS = { "docs/long.md": { reference: "Reference", howItWorks: "How it works" } };

function read(changed = {}, options = {}) {
  const root = mkdtempSync(join(scratch, "repository-"));
  for (const [path, content] of Object.entries({ ...FILES, ...changed })) {
    mkdirSync(join(root, dirname(path)), { recursive: true });
    writeFileSync(join(root, path), content);
  }
  const pages = readPages({ root, base: "/base/", repository, splits: SPLITS, mainGuides: MAIN_GUIDES, ...options });
  return Object.fromEntries(pages.map((page) => [page.id, page]));
}

const short = (text) => read({ "docs/short.md": `# Short\n\n${text}\n` })["docs/short"].html;

test("the site shows each guide of docs/README.md, and not those for work on Jidoka", () => {
  assert.deepEqual(Object.keys(read()), [
    "docs/long",
    "docs/long/reference",
    "docs/long/how-it-works",
    "docs/short",
    "docs/security",
  ]);
});

test("a page takes its title from its first heading, and does not repeat it", () => {
  const page = read()["docs/short"];
  assert.equal(page.title, "Short");
  assert.equal(page.html.trim(), "<p>Text.</p>");
  assert.equal(page.description, "Read a short guide.");
});

test("each part of a split guide has its own sections", () => {
  const pages = read();
  const headings = (id) => pages[id].headings.map(({ depth, text }) => `${depth} ${text}`);
  assert.deepEqual(headings("docs/long"), ["2 Do a task"]);
  assert.deepEqual(headings("docs/long/reference"), ["2 Fields", "3 Rare fields"]);
  assert.deepEqual(headings("docs/long/how-it-works"), ["2 Why", "2 Limits", "3 One limit"]);
  assert.equal(pages["docs/long/reference"].title, "The long guide: reference");
  assert.deepEqual(pages["docs/long/reference"].parts, [
    { label: "Guide", href: "/base/docs/long/", current: false },
    { label: "Reference", href: "/base/docs/long/reference/", current: true },
    { label: "How it works", href: "/base/docs/long/how-it-works/", current: false },
  ]);
});

test("a first heading that is not the name of the part stays", () => {
  const long = LONG.replace("## How it works", "## How a run works");
  const page = read({ "docs/long.md": long }, { splits: { "docs/long.md": { howItWorks: "How a run works" } } })["docs/long/how-it-works"];
  assert.deepEqual(page.headings.map(({ depth, text }) => `${depth} ${text}`).slice(0, 2), ["2 How a run works", "3 Why"]);
});

test("a link to a heading goes to the page that holds it", () => {
  const { html } = read()["docs/long"];
  assert.match(html, /href="\/base\/docs\/long\/reference\/#fields"/);
  assert.match(html, /href="\/base\/docs\/long\/how-it-works\/#why"/);
});

for (const [link, address] of [
  ["long.md", "/base/docs/long/"],
  ["./long.md#do-a-task", "/base/docs/long/#do-a-task"],
  ["long.md#rare-fields", "/base/docs/long/reference/#rare-fields"],
  ["long.md#how-it-works", "/base/docs/long/how-it-works/"],
  ["long.md#the-long-guide", "/base/docs/long/"],
  ["../SECURITY.md", "/base/docs/security/"],
  ["development.md#tests", `${repository}/blob/main/docs/development.md#tests`],
  ["README.md", `${repository}/blob/main/docs/README.md`],
  ["../examples/pipelines/", `${repository}/tree/main/examples/pipelines`],
  ["../examples/pipelines/one.yaml", `${repository}/blob/main/examples/pipelines/one.yaml`],
  ["https://other.test/a.md#b", "https://other.test/a.md#b"],
]) {
  test(`a link to ${link} goes to ${address}`, () => {
    assert.ok(short(`[x](${link})`).includes(`href="${address}"`), short(`[x](${link})`));
  });
}

for (const [link, problem] of [
  ["gone.md", "which does not exist"],
  ["long.md#gone", "but docs/long.md has no heading #gone"],
  ["development.md#gone", "but docs/development.md has no heading #gone"],
  ["#gone", "but docs/short.md has no heading #gone"],
  ["../../elsewhere.md", "which is outside the repository"],
  ["/docs/long.md", "which is outside the repository"],
]) {
  test(`a link to ${link} fails and names the file and the line`, () => {
    assert.throws(() => short(`Text.\n\n- [x](${link})`), (error) => error.message.includes(`docs/short.md:5: links to ${link}, ${problem}`));
  });
}

test("one build reports each problem", () => {
  assert.throws(() => short("[x](a.md)\n[y](b.md)"), /links to a\.md[^]*links to b\.md/);
});

test("a guide that docs/README.md does not list fails", () => {
  assert.throws(() => read({ "docs/new.md": "# New\n" }), /docs\/new\.md:1: is not in docs\/README\.md/);
});

test("a listed guide that does not exist fails", () => {
  assert.throws(() => read({ "docs/README.md": INDEX.replace("short.md", "gone.md") }), /lists docs\/gone\.md, which does not exist/);
});

test("a split that names no heading, or no guide, fails", () => {
  const split = (file, starts) => () => read({}, { splits: { [file]: starts } });
  assert.throws(split("docs/long.md", { reference: "Settings" }), /docs\/long\.md has 0 headings "## Settings", not 1/);
  assert.throws(split("docs/long.md", { reference: "Limits", howItWorks: "How it works" }), /comes before the part/);
  assert.throws(split("docs/development.md", { reference: "Tests" }), /is not a guide on the site/);
});

test("HTML in a guide shows as text", () => {
  const html = short('<script>alert(1)</script>\n\nText <img src="x" onerror="alert(1)">.');
  assert.ok(!/<(script|img)/.test(html), html);
  assert.match(html, /&lt;script&gt;alert\(1\)&lt;\/script&gt;/);
});

test("a comment in a guide does not show", () => {
  assert.equal(short("<!-- a -->\n\nText.<!-- b -->").trim(), "<p>Text.</p>");
});

test("a diagram is an SVG with no style and no address of another host", () => {
  const html = short('```mermaid\nflowchart LR\n  A["<script>x</script>"] -->|to| B[(Store)]\n```');
  assert.match(html, /<div class="diagram" role="img" aria-label="Diagram: Short" tabindex="0"><svg /);
  assert.ok(!/<style|\sstyle=|<script|url\((?!#)|@import/.test(html), html);
  assert.match(drawDiagram("flowchart LR\n  A --> B"), /<polyline class="edge"/);
});

test("a name in a table does not break, and an address breaks after a slash", () => {
  const html = short("| Setting | Use |\n| --- | --- |\n| `merge-gate` | Run `jidoka merge` at `https://a.test/b` |");
  assert.match(html, /<div class="table" role="group" aria-label="Table" tabindex="0"><table>/);
  assert.match(html, /<code class="name">merge-gate<\/code>/);
  assert.match(html, /<code>jidoka merge<\/code>/);
  assert.match(html, /<code>https:\/\/<wbr>a\.test\/<wbr>b<\/code>/);
});

test("only a paragraph that starts with the label is a caution", () => {
  assert.match(short("**Caution:** Back up first."), /<p class="caution"><strong>Caution:<\/strong>/);
  assert.match(short("**Warning:** Keep it secret."), /<p class="caution">/);
  assert.ok(!short("A **Warning:** in a text.\n\n**Note:** Text.").includes("caution"));
});

test("the search has the text of each section, with the blocks apart", () => {
  const { sections } = read({ "docs/short.md": "# Short\n\nTop.\n\n## One\n\n- a\n- `b`\n\n| C | D |\n| --- | --- |\n| e | f |\n\n```mermaid\nflowchart LR\n  X --> Y\n```\n\n### Two\n" })["docs/short"];
  assert.deepEqual(sections, [
    { heading: "", anchor: "_top", text: "Top." },
    { heading: "One", anchor: "one", text: "a b C D e f" },
    { heading: "Two", anchor: "two", text: "" },
  ]);
});

test("the docs home shows one to three guides of each group", () => {
  const main = (...files) => () => read({}, { mainGuides: files });
  assert.throws(main("docs/long.md"), /has 0 guides of the group "Understand it", not 1 to 3/);
  assert.throws(main(...MAIN_GUIDES, "docs/development.md"), /names docs\/development\.md, which is not a guide on the site/);
});

test("the split table fits the guides of the repository", () => {
  const root = fileURLToPath(new URL("../../..", import.meta.url));
  const pages = readPages({ root, base: "/", repository, splits, mainGuides });
  assert.ok(pages.length > readGroups(root).flatMap(({ guides }) => guides).length);
});
