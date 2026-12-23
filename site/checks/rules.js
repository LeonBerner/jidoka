import { createHash } from "node:crypto";
import { posix } from "node:path";
import { parse } from "parse5";

const EMBEDS = new Set(["form", "iframe", "frame", "object", "embed", "fencedframe"]);
const LINK_SCHEMES = new Set(["http:", "https:", "mailto:", "tel:"]);
const LINK_RELS = new Set(["alternate", "author", "canonical", "help", "license", "me", "next", "prev", "sitemap"]);
const SCRIPT_TYPES = /^(|module|importmap|speculationrules|(text|application)\/(x-)?(java|ecma)script)$/i;
const INLINE_ELEMENTS = new Set(["a", "abbr", "b", "bdi", "em", "i", "mark", "s", "small", "span", "strong", "sub", "sup", "u", "wbr"]);

const POLICY_SOURCE = /^'(self|none|sha(256|384|512)-[\w+/=-]+)'$/i;
const POLICY_REQUIRED = ["default-src", "base-uri", "form-action"];
const POLICY_WITHOUT_SOURCES = new Set(["upgrade-insecure-requests", "require-trusted-types-for", "trusted-types"]);

const COOKIE = /\.\s*cookie\b|\[\s*["'`]cookie["'`]\s*\]|\bcookieStore\b/;
const HTML_SINK =
  /\b(innerHTML|outerHTML|insertAdjacentHTML|setHTMLUnsafe|parseHTMLUnsafe|createContextualFragment|DOMParser|srcdoc)\b|\bdocument\s*\.\s*write|\beval\s*\(|\bnew\s+Function\b/;

const SHELL = String.raw`\b(ba|da|z|k)?sh\b`;
const FETCH = String.raw`\b(curl|wget)\b`;
const RUNS_A_DOWNLOAD = new RegExp(String.raw`${FETCH}.*\|.*${SHELL}|${SHELL}.*[<$]\(\s*${FETCH}`);

export function checkConfig(config) {
  const problems = [];
  if (config.adapter) problems.push(`the Astro configuration has the server adapter ${config.adapter.name}`);
  if (config.output !== "static") problems.push(`the Astro configuration sets output to ${config.output}, not static`);
  return problems;
}

export function checkRoutes(routes) {
  return routes
    .filter((route) => route.origin !== "internal" && !route.isPrerendered)
    .map((route) => `${route.entrypoint} is an on-demand page: remove \`prerender = false\``);
}

/**
 * Checks the built files, a Map from each path in the build output to its bytes.
 * Returns one line for each problem.
 */
export function checkFiles(files, { site, base, install }) {
  const root = new URL(`${base.replace(/\/$/, "")}/`, site);
  const pages = new Map();
  for (const [path, content] of files) {
    if (path.endsWith(".html")) pages.set(path, readPage(content.toString()));
  }

  const problems = [];
  if (!pages.get("index.html")?.lines.includes(install)) problems.push(`index.html: ${withoutInstall(install)}`);
  for (const [path, page] of pages) {
    const url = new URL(path.replace(/(^|\/)index\.html$/, "$1"), root);
    const add = (problem) => problems.push(`${path}: ${problem}`);
    checkPolicy(page, add);
    checkElements(page, add);
    checkMetadata(page, { url, root, files }, add);
    if (path === "404.html") checkEveryDepth(page, { url, root }, add);
    checkInstall(page, install, add);
    for (const link of page.links) checkLink(link, { url, root, files, pages }, add);
    for (const resource of page.resources) checkResource(resource, { url, root, files }, add);
  }
  for (const [path, content] of files) {
    const add = (problem) => problems.push(`${path}: ${problem}`);
    if (/\.m?js$/.test(path)) checkScript(content.toString(), add);
    if (path.endsWith(".css")) {
      const url = new URL(path, root);
      for (const resource of cssResources(content.toString())) checkResource(resource, { url, root, files }, add);
    }
  }
  return problems;
}

/** Checks that the HTML of the landing page shows the install command, and no other one. */
export function checkLandingPage(html, install) {
  const page = readPage(html);
  const problems = page.lines.includes(install) ? [] : [withoutInstall(install)];
  checkInstall(page, install, (problem) => problems.push(problem));
  return problems;
}

function withoutInstall(install) {
  return `does not show the install command of README.md: ${install}`;
}

function readPage(html) {
  // With scripting on, parse5 reads the content of a noscript element as text, and no rule sees it.
  const document = parse(html, { scriptingEnabled: false });
  const page = { elements: [], ids: new Set(), links: [], resources: [], lines: [] };
  let text = "";

  const visit = (node, parent) => {
    if (node.nodeName === "#text") {
      const kept = inside(node, "pre") ? node.value : node.value.replace(/\s+/g, " ");
      if (!["script", "style"].includes(parent.name)) text += kept;
      return;
    }
    if (!node.tagName) {
      for (const child of node.childNodes ?? []) visit(child, parent);
      return;
    }
    const element = { name: node.tagName, attrs: attributes(node), parent: parent?.name, content: textOf(node) };
    page.elements.push(element);
    collect(element, page);
    const breaks = !INLINE_ELEMENTS.has(element.name);
    if (breaks) text += "\n";
    for (const child of [...node.childNodes, ...(node.content?.childNodes ?? [])]) visit(child, element);
    if (breaks) text += "\n";
  };
  visit(document);

  page.lines = text.replace(/\\\n\s*/g, "").split("\n").map((line) => line.trim());
  return page;
}

function inside(node, name) {
  for (let parent = node.parentNode; parent; parent = parent.parentNode) {
    if (parent.tagName === name) return true;
  }
  return false;
}

function attributes(node) {
  return Object.fromEntries(node.attrs.map(({ name, value }) => [name, value]));
}

function textOf(node) {
  return node.childNodes.map((child) => child.value ?? "").join("");
}

function collect({ name, attrs, content }, page) {
  if (attrs.id) page.ids.add(attrs.id);
  if (name === "a" && attrs.name) page.ids.add(attrs.name);

  if (name === "a" || name === "area") {
    if (attrs.href !== undefined) page.links.push(attrs.href);
  } else if (name === "link") {
    const rels = (attrs.rel ?? "").toLowerCase().split(/\s+/);
    if (attrs.href !== undefined) (rels.every((rel) => LINK_RELS.has(rel)) ? page.links : page.resources).push(attrs.href);
  } else if (name === "image" || name === "use") {
    if (attrs.href !== undefined) page.resources.push(attrs.href);
  }
  for (const attribute of ["src", "poster", "background"]) {
    if (attrs[attribute] !== undefined) page.resources.push(attrs[attribute]);
  }
  for (const set of [attrs.srcset, attrs.imagesrcset]) {
    if (set) page.resources.push(...set.split(",").map((candidate) => candidate.trim().split(/\s+/)[0]));
  }
  if (name === "style") page.resources.push(...cssResources(content));
}

function cssResources(css) {
  const code = css.replace(/\/\*[\s\S]*?\*\//g, "");
  const urls = [...code.matchAll(/url\(\s*(?:"([^"]*)"|'([^']*)'|([^)\s]*))\s*\)/gi)];
  const imports = [...code.matchAll(/@import\s*(?:"([^"]*)"|'([^']*)')/gi)];
  return [...urls, ...imports].map((match) => match[1] ?? match[2] ?? match[3]);
}

function checkPolicy(page, add) {
  const isPolicy = ({ name, attrs }) => name === "meta" && attrs["http-equiv"]?.toLowerCase() === "content-security-policy";
  const policies = page.elements.filter(isPolicy);
  if (policies.length !== 1 || policies[0].parent !== "head") {
    add("must have one Content Security Policy, in a meta tag in its head");
    return;
  }
  const covered = page.elements.findIndex(({ name }) => ["script", "style", "link", "img"].includes(name));
  if (covered !== -1 && covered < page.elements.indexOf(policies[0])) {
    add("loads something before its Content Security Policy, which does not cover it");
  }

  const directives = new Map();
  for (const directive of (policies[0].attrs.content ?? "").split(";")) {
    const [name, ...sources] = directive.trim().split(/\s+/);
    if (name && !directives.has(name.toLowerCase())) directives.set(name.toLowerCase(), sources);
  }
  for (const name of POLICY_REQUIRED) {
    if (!directives.has(name)) add(`its Content Security Policy has no ${name}`);
  }
  for (const [name, sources] of directives) {
    if (POLICY_WITHOUT_SOURCES.has(name)) continue;
    for (const source of sources) {
      if (!POLICY_SOURCE.test(source)) add(`its Content Security Policy allows ${source} in ${name}`);
    }
  }

  const allowed = (kind) => directives.get(`${kind}-src-elem`) ?? directives.get(`${kind}-src`) ?? directives.get("default-src") ?? [];
  for (const { name, attrs, content } of page.elements) {
    const runs = name === "script" && attrs.src === undefined && SCRIPT_TYPES.test(attrs.type ?? "");
    if (!runs && name !== "style") continue;
    const hashes = ["sha256", "sha384", "sha512"].map((kind) => `'${kind}-${createHash(kind).update(content).digest("base64")}'`);
    if (!hashes.some((hash) => allowed(name).includes(hash))) {
      add(`has an inline ${name} with no hash in its Content Security Policy`);
    }
  }
}

function checkElements(page, add) {
  for (const { name, attrs, content } of page.elements) {
    if (EMBEDS.has(name)) add(`has a ${name}`);
    if (name === "base") add("has a base element, which changes where every link goes");
    if (name === "meta" && attrs["http-equiv"]?.toLowerCase() === "set-cookie") add("sets a cookie");
    if (name === "script") checkScript(content, add);
    for (const attribute of Object.keys(attrs)) {
      if (attribute === "style" || attribute.startsWith("on")) {
        add(`has inline code in the ${attribute} attribute of a ${name}: move it to a file`);
      }
    }
  }
}

function checkMetadata(page, { url, root, files }, add) {
  const head = page.elements.filter(({ parent }) => parent === "head");
  const one = (label, values) => {
    if (values.length === 1 && values[0]?.trim()) return values[0];
    add(`must have one ${label} in its head`);
  };
  const meta = (key) =>
    one(key, head.filter(({ name, attrs }) => name === "meta" && (attrs.property ?? attrs.name) === key).map(({ attrs }) => attrs.content));

  one("title", head.filter(({ name }) => name === "title").map(({ content }) => content));
  for (const key of ["description", "og:title", "og:description", "twitter:card"]) meta(key);

  const canonical = one("canonical link", head.filter(({ attrs }) => attrs.rel === "canonical").map(({ attrs }) => attrs.href));
  for (const [label, address] of [["canonical link", canonical], ["og:url", meta("og:url")]]) {
    if (address && address !== url.href) add(`has the ${label} ${address}, not its own address ${url.href}`);
  }

  // Another site reads the address of the card, so a relative one means nothing there.
  const card = meta("og:image");
  if (card && !URL.canParse(card)) add(`has the og:image ${card}, which is not a full address`);
  else if (card) checkResource(card, { url, root, files }, add);
}

function checkEveryDepth(page, { url, root }, add) {
  const deep = new URL("a/deep/address/", root);
  for (const address of [...page.links, ...page.resources]) {
    if (address.startsWith("#") || !URL.canParse(address, url)) continue;
    if (new URL(address, url).href !== new URL(address, deep).href) {
      add(`has the relative address ${address}, which breaks below the top of the site`);
    }
  }
}

function checkScript(code, add) {
  if (COOKIE.test(code)) add("has a script that uses cookies");
  const sink = code.match(HTML_SINK)?.[0];
  if (sink) add(`has a script that can put text into the page as HTML, with ${sink}: use textContent or an element`);
  if (RUNS_A_DOWNLOAD.test(code)) add("has an install command in a script: read it from the page");
}

function checkInstall(page, install, add) {
  const values = page.elements.flatMap(({ attrs }) => Object.values(attrs));
  for (const text of [...page.lines, ...values]) {
    if (RUNS_A_DOWNLOAD.test(text) && text !== install) {
      add(`shows an install command that is not the one in README.md: ${text}`);
    }
  }
}

function checkLink(href, { url, root, files, pages }, add) {
  if (!URL.canParse(href, url)) {
    add(`links to ${href}, which is not an address`);
    return;
  }
  const target = new URL(href, url);
  if (!LINK_SCHEMES.has(target.protocol)) add(`links to ${href}, and only a web, mail or phone link is safe`);
  if (target.origin !== root.origin) return;

  const path = filePath(target, root);
  if (path === undefined) {
    add(`links to ${href}, which is outside the base path ${root.pathname}`);
  } else if (!files.has(path)) {
    const page = files.has(posix.join(path, "index.html"));
    add(`links to ${href}, which ${page ? "needs a slash at its end" : "does not exist"}`);
  } else {
    // A browser scrolls to the text after `:~:`, so only the part before it is an anchor.
    const anchor = decode(target.hash.slice(1).split(":~:")[0]);
    if (anchor && anchor !== "top" && !pages.get(path)?.ids.has(anchor)) {
      add(`links to ${href}, but ${path} has no anchor #${anchor}`);
    }
  }
}

function checkResource(address, { url, root, files }, add) {
  if (address.startsWith("#")) return;
  if (!URL.canParse(address, url)) {
    add(`loads ${address}, which is not an address`);
    return;
  }
  const target = new URL(address, url);
  if (target.origin !== root.origin) {
    const shown = address.length > 80 ? `${address.slice(0, 80)}...` : address;
    add(`loads ${shown}, which is not a file of the site`);
    return;
  }
  const path = filePath(target, root);
  if (path === undefined) add(`loads ${address}, which is outside the base path ${root.pathname}`);
  else if (!files.has(path)) add(`loads ${address}, which does not exist`);
}

function filePath(target, root) {
  if (!target.pathname.startsWith(root.pathname)) return undefined;
  const path = decode(target.pathname.slice(root.pathname.length));
  return path === "" || path.endsWith("/") ? `${path}index.html` : path;
}

function decode(text) {
  try {
    return decodeURIComponent(text);
  } catch {
    return text;
  }
}
