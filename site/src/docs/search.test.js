import assert from "node:assert/strict";
import { test } from "node:test";
import { fileURLToPath } from "node:url";
import { readPages } from "./guides.js";
import { mainGuides } from "./main-guides.js";
import { buildIndex, search, snippet } from "./search.js";
import { splits } from "./split.js";

const root = fileURLToPath(new URL("../../..", import.meta.url));
const guides = buildIndex(readPages({ root, base: "/", repository: "https://code.test", splits, mainGuides }));

for (const [word, label] of [
  ["gate", "Gates"],
  ["kubernetes", "Runners"],
  ["linear", "Linear"],
  ["auto-merge", "Merging"],
  ["credentials", "Credentials"],
  ["gvisor", "Runners"],
  ["cron", "Automations"],
  ["budget", "Budgets and prices"],
]) {
  test(`${label} is the first result for ${word}`, () => {
    const results = search(guides, word);
    assert.equal(results[0].label, label, JSON.stringify(results.map(({ label, part, heading, score }) => [label, part, heading, score])));
  });
}

const page = (label, sections, more = {}) => ({
  guide: `/${label}/`,
  address: `/${label}/`,
  group: "",
  label,
  part: "",
  summary: "",
  sections: sections.map(([heading, text]) => ({ heading, anchor: heading.toLowerCase() || "_top", text })),
  ...more,
});
const find = (pages, query) => search(buildIndex(pages), query).map(({ address }) => address);

test("a word matches only the start of a word", () => {
  assert.deepEqual(find([page("A", [["", "They aggregate."]]), page("B", [["", "Two gates."]])], "gate"), ["/B/#_top"]);
});

test("each word of the query must match", () => {
  assert.deepEqual(find([page("A", [["", "red"]]), page("B", [["", "red blue"]])], "blue RED"), ["/B/#_top"]);
});

test("a result goes to the section that matches best", () => {
  assert.deepEqual(find([page("A", [["", "a lamp"], ["Lamp", "text"]])], "lamp"), ["/A/#lamp"]);
});

test("a split guide shows once, with its best page", () => {
  const parts = [page("A", [["", "a lamp"]]), page("A", [["Lamp", "a lamp"]], { address: "/A/reference/" })];
  assert.deepEqual(find(parts, "lamp"), ["/A/reference/#lamp"]);
});

test("a page with tasks comes before a page that describes", () => {
  const described = page("A", [["Lamp", "a lamp"]], { group: "Understand Jidoka" });
  assert.deepEqual(find([described, page("B", [["Lamp", "a lamp"]])], "lamp"), ["/B/#lamp", "/A/#lamp"]);
});

test("the name of a guide goes to its top", () => {
  assert.deepEqual(find([page("Lamps", [["", "Text."], ["More", "lamps lamps lamps"]])], "lamps"), ["/Lamps/#_top"]);
});

test("a hyphen and an underscore are the same", () => {
  assert.deepEqual(find([page("A", [["", "Set auto_merge."]])], "auto-merge"), ["/A/#_top"]);
});

test("characters with a meaning in a pattern are only text", () => {
  assert.deepEqual(find([page("A", [["", "abc"]])], "a.c ("), []);
  assert.deepEqual(find([page("A", [["", "a (b"]])], "(b"), ["/A/#_top"]);
});

test("an empty query has no results", () => {
  assert.deepEqual(find([page("A", [["", "text"]])], "  "), []);
});

test("a snippet marks each match and keeps the text as it is", () => {
  const parts = snippet("Set Auto_merge to <b>on</b> to auto-merge.", ["auto-merge"]);
  assert.deepEqual(parts.filter(({ match }) => match).map(({ text }) => text), ["Auto_merge", "auto-merge"]);
  assert.equal(parts.map(({ text }) => text).join(""), "Set Auto_merge to <b>on</b> to auto-merge.");
});

test("a snippet of a long text starts at a word near the match", () => {
  const parts = snippet(`${"word ".repeat(40)}lamp ${"word ".repeat(40)}`, ["lamp"]);
  assert.deepEqual(parts.map(({ text }) => text).slice(0, 2), ["… ", "word ".repeat(parts[1].text.length / 5)]);
  assert.equal(parts[2].text, "lamp");
  assert.ok(parts.at(-1).text.endsWith("word …"));
});
