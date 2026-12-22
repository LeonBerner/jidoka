import { existsSync, readdirSync, readFileSync, statSync } from "node:fs";
import { join, posix } from "node:path";
import Slugger from "github-slugger";
import { hastToHtml, markdownToHast } from "satteri";
import { drawDiagram } from "./diagram.js";

const INDEX = "docs/README.md";
const UNPUBLISHED_GROUP = "Work on Jidoka";
const PARTS = {
  guide: { label: "Guide", path: "" },
  reference: { label: "Reference", path: "reference/", describe: (title) => `${title}: the settings, fields, commands and values.` },
  howItWorks: { label: "How it works", path: "how-it-works/", describe: (title) => `${title}: what Jidoka does and why, and the limits.` },
};

/** Reads the groups of docs/README.md that the site shows, with the guides of each in order. */
export function readGroups(root) {
  const groups = readIndex(root);
  if (!groups.some(({ label }) => label === UNPUBLISHED_GROUP)) {
    throw new Error(`${INDEX} has no group "${UNPUBLISHED_GROUP}", which the site leaves out`);
  }
  return groups.filter(({ label }) => label !== UNPUBLISHED_GROUP);
}

/**
 * Reads each guide that docs/README.md publishes, and returns the pages of the site that show it.
 * Throws one error that names the file and the line of each problem.
 */
export function readPages({ root, base, repository, splits, mainGuides }) {
  const problems = findUnlisted(root);
  const guides = new Map();
  for (const { label: group, guides: listed } of readGroups(root)) {
    for (const { file, id, label, summary } of listed) {
      if (!existsSync(join(root, file))) problems.push(`${INDEX}: lists ${file}, which does not exist`);
      else guides.set(file, { ...readGuide(root, file), id, group, label, address: `${base}${id}/`, summary });
    }
    checkMainGuides(group, listed, mainGuides, problems);
  }
  for (const file of mainGuides) {
    if (!guides.has(file)) problems.push(`site/src/docs/main-guides.js: names ${file}, which is not a guide on the site`);
  }
  for (const [file, starts] of Object.entries(splits)) {
    if (guides.has(file)) splitGuide(guides.get(file), starts, problems);
    else problems.push(`site/src/docs/split.js: splits ${file}, which is not a guide on the site`);
  }

  const anchors = new Map();
  for (const guide of guides.values()) {
    for (const link of elements(guide.tree, "a")) resolveLink(link, guide, { root, repository, guides, anchors }, problems);
  }
  if (problems.length > 0) throw new Error(`The guides have problems:\n${problems.map((problem) => `  ${problem}`).join("\n")}`);
  return [...guides.values()].flatMap(renderPages);
}

function readIndex(root) {
  const groups = [];
  for (const node of parse(root, INDEX).children) {
    if (node.tagName === "h2") groups.push({ label: textOf(node), guides: [] });
    for (const row of elements(node, "tr")) {
      const [name, use] = elements(row, "td");
      const [link] = name ? elements(name, "a") : [];
      if (!link) continue;
      const file = posix.join("docs", link.properties.href);
      groups.at(-1).guides.push({ file, id: idOf(file), label: textOf(link), summary: textOf(use) });
    }
  }
  return groups;
}

function checkMainGuides(group, listed, mainGuides, problems) {
  const count = listed.filter(({ file }) => mainGuides.includes(file)).length;
  if (count < 1 || count > 3) problems.push(`site/src/docs/main-guides.js: has ${count} guides of the group "${group}", not 1 to 3`);
}

/** The address of a guide under the base path, such as docs/pipelines for docs/pipelines.md. */
function idOf(file) {
  return posix.join("docs", file.replace(/^docs\//, "").replace(/\.md$/, "").toLowerCase());
}

function findUnlisted(root) {
  const listed = new Set(readIndex(root).flatMap(({ guides }) => guides.map(({ file }) => file)));
  return readdirSync(join(root, "docs"), { recursive: true })
    .map((path) => posix.join("docs", path.replaceAll("\\", "/")))
    // docs/adr/README.md lists the decisions.
    .filter((file) => file.endsWith(".md") && file !== INDEX && !file.startsWith("docs/adr/"))
    .filter((file) => !listed.has(file))
    .sort()
    .map((file) => `${file}:1: is not in ${INDEX}, so nobody can find it`);
}

function readGuide(root, file) {
  const tree = parse(root, file);
  const headings = readHeadings(tree);
  const title = headings[0];
  if (title?.depth !== 1) throw new Error(`${file}:1: must start with its title, a heading of level 1`);
  tree.children = tree.children.filter((node) => node !== title.node);
  const guide = { file, tree, title: title.text, starts: [{ part: "guide", index: 0 }] };
  // The title of the page replaces this heading, so a link to it goes to the top of the page.
  guide.anchors = new Map(headings.map(({ id: anchor, node }) => [anchor, { part: "guide", hash: node === title.node ? "" : `#${anchor}` }]));
  return guide;
}

function splitGuide(guide, starts, problems) {
  const nodes = guide.tree.children;
  for (const part of ["reference", "howItWorks"]) {
    const text = starts[part];
    if (!text) continue;
    const found = nodes.flatMap((node, index) => (node.tagName === "h2" && textOf(node) === text ? [index] : []));
    if (found.length !== 1) {
      problems.push(`site/src/docs/split.js: ${guide.file} has ${found.length} headings "## ${text}", not 1`);
    } else if (found[0] <= guide.starts.at(-1).index) {
      problems.push(`site/src/docs/split.js: "${text}" in ${guide.file} comes before the part that it must follow`);
    } else {
      guide.starts.push({ part, index: found[0] });
    }
  }
  for (const { part, nodes: content } of partsOf(guide)) {
    for (const node of content) {
      for (const heading of elements(node, ...HEADINGS)) guide.anchors.get(heading.properties.id).part = part;
    }
    const [first] = content;
    if (part !== "guide" && textOf(first) === PARTS[part].label) guide.anchors.get(first.properties.id).hash = "";
  }
}

function partsOf({ tree, starts }) {
  return starts.map(({ part, index }, position) => ({ part, nodes: tree.children.slice(index, starts[position + 1]?.index) }));
}

function resolveLink(link, guide, { root, repository, guides, anchors }, problems) {
  const { href } = link.properties;
  if (/^[a-z][a-z\d+.-]*:/i.test(href)) return;
  const add = (problem) => problems.push(`${guide.file}:${link.position.start.line}: links to ${href}, ${problem}`);
  const [path, anchor] = href.split("#");
  const file = path === "" ? guide.file : posix.join(posix.dirname(guide.file), decodeURIComponent(path));
  if (path.startsWith("/") || file.startsWith("..")) return add("which is outside the repository");

  const target = guides.get(file);
  if (target) {
    const place = anchor ? target.anchors.get(anchor) : { part: "guide", hash: "" };
    if (!place) return add(`but ${file} has no heading #${anchor}`);
    link.properties.href = target.address + PARTS[place.part].path + place.hash;
    return;
  }
  if (!existsSync(join(root, file))) return add("which does not exist");
  if (anchor && file.endsWith(".md")) {
    if (!anchors.has(file)) anchors.set(file, readAnchors(root, file));
    if (!anchors.get(file).has(anchor)) return add(`but ${file} has no heading #${anchor}`);
  }
  const kind = statSync(join(root, file)).isDirectory() ? "tree" : "blob";
  link.properties.href = `${repository}/${kind}/main/${encodeURI(file.replace(/\/$/, ""))}${anchor ? `#${anchor}` : ""}`;
}

function renderPages(guide) {
  const parts = partsOf(guide);
  return parts.map(({ part, nodes }) => {
    const { label, path, describe } = PARTS[part];
    const content = part === "guide" ? nodes : withoutOpening(nodes, label);
    const headings = content.flatMap((node) => elements(node, ...HEADINGS));
    const shown = safe(content, guide.title);
    return {
      id: posix.join(guide.id, path).replace(/\/$/, ""),
      title: part === "guide" ? guide.title : `${guide.title}: ${label.toLowerCase()}`,
      description: describe?.(guide.title) ?? `${guide.summary}.`,
      file: guide.file,
      guide: guide.address,
      address: guide.address + path,
      part: part === "guide" ? "" : label,
      group: guide.group,
      label: guide.label,
      summary: guide.summary,
      parts: parts.length === 1 ? [] : parts.map((other) => ({
        label: PARTS[other.part].label,
        href: guide.address + PARTS[other.part].path,
        current: other.part === part,
      })),
      headings: headings.map((node) => ({ depth: Number(node.tagName[1]), slug: node.properties.id, text: textOf(node) })),
      sections: readSections(shown),
      html: hastToHtml(withLooks(shown)),
    };
  });
}

/** Leaves out a first heading that repeats the title of the page, and lifts the headings under it. */
function withoutOpening([first, ...rest], label) {
  if (textOf(first) !== label) return [first, ...rest];
  const next = rest.findIndex(({ tagName }) => tagName === "h2");
  for (const node of rest.slice(0, next === -1 ? undefined : next)) {
    for (const heading of elements(node, ...HEADINGS)) heading.tagName = `h${heading.tagName[1] - 1}`;
  }
  return rest;
}

function readSections(nodes) {
  const sections = [{ heading: "", anchor: "_top", text: "" }];
  for (const node of nodes) {
    if (HEADINGS.includes(node.tagName)) sections.push({ heading: textOf(node), anchor: node.properties.id, text: "" });
    else sections.at(-1).text += `${spacedTextOf(node)} `;
  }
  return sections
    .map((section) => ({ ...section, text: section.text.replace(/\s+/g, " ").trim() }))
    .filter(({ heading, text }) => heading || text);
}

function withLooks(nodes) {
  return nodes.map((node) => {
    if (!node.children) return node;
    const shown = { ...node, children: withLooks(node.children) };
    if (node.tagName === "table") return element("div", { className: ["table"], role: "group", ariaLabel: "Table", tabIndex: 0 }, [shown]);
    if (["td", "th"].includes(node.tagName)) return { ...shown, children: shown.children.map(breakCode) };
    if (isCaution(node)) return { ...shown, properties: { ...node.properties, className: ["caution"] } };
    return shown;
  });
}

function breakCode(node) {
  if (node.tagName !== "code") return node.children ? { ...node, children: node.children.map(breakCode) } : node;
  const text = textOf(node);
  if (/^[\w.$-]+$/.test(text)) return { ...node, properties: { ...node.properties, className: ["name"] } };
  const pieces = text.split(/(?<=[/:])(?=[^/:\s])/).flatMap((value) => [element("wbr", {}, []), { type: "text", value }]);
  return { ...node, children: pieces.slice(1) };
}

function isCaution({ tagName, children: [first] }) {
  return tagName === "p" && first?.tagName === "strong" && /^(Caution|Warning):$/.test(textOf(first));
}

/**
 * Makes the tree safe to write as HTML: HTML in a guide shows as text, and a comment goes away. The
 * only HTML that stays raw is a diagram that the build drew.
 */
function safe(nodes, title) {
  return nodes.flatMap((node) => {
    if (node.type === "raw") return /^\s*<!--[\s\S]*-->\s*$/.test(node.value) ? [] : [{ type: "text", value: node.value }];
    if (node.tagName === "pre") {
      const [code] = node.children;
      if (code.properties.className?.includes("language-mermaid")) return [diagram(textOf(code), title)];
      return [{ ...node, properties: { ...node.properties, tabIndex: 0 } }];
    }
    return [node.children ? { ...node, children: safe(node.children, title) } : node];
  });
}

function diagram(source, title) {
  const properties = { className: ["diagram"], role: "img", ariaLabel: `Diagram: ${title}`, tabIndex: 0 };
  return element("div", properties, [{ type: "raw", value: drawDiagram(source) }]);
}

function element(tagName, properties, children) {
  return { type: "element", tagName, properties, children };
}

const HEADINGS = ["h1", "h2", "h3", "h4", "h5", "h6"];

function readHeadings(tree) {
  const slugger = new Slugger();
  return elements(tree, ...HEADINGS).map((node) => {
    const text = textOf(node);
    node.properties = { ...node.properties, id: slugger.slug(text) };
    return { node, text, id: node.properties.id, depth: Number(node.tagName[1]) };
  });
}

function readAnchors(root, file) {
  const source = readFileSync(join(root, file), "utf8");
  const named = [...source.matchAll(/<a (?:id|name)="([^"]+)"/g)].map((match) => match[1]);
  return new Set([...named, ...readHeadings(parse(root, file)).map(({ id }) => id)]);
}

function parse(root, file) {
  return markdownToHast(readFileSync(join(root, file), "utf8"));
}

function elements(node, ...names) {
  const below = (node.children ?? []).flatMap((child) => elements(child, ...names));
  return names.includes(node.tagName) ? [node, ...below] : below;
}

const BLOCKS = new Set(["p", "li", "tr", "td", "th", "pre", "blockquote"]);

function spacedTextOf(node) {
  if (node.type === "text") return node.value;
  const text = (node.children ?? []).map(spacedTextOf).join("");
  return BLOCKS.has(node.tagName) ? `${text} ` : text;
}

function textOf(node) {
  if (node.type === "text") return node.value;
  return (node.children ?? []).map(textOf).join("");
}
