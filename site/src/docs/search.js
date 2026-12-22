const LIMIT = 8;
const DESCRIPTIONS = "Understand Jidoka";
const SNIPPET = 140;

export function buildIndex(pages) {
  return pages.map(({ guide, address, group, label, part, summary, sections }) => ({
    guide,
    address,
    label,
    part,
    tasks: part === "" && group !== DESCRIPTIONS,
    summary,
    sections: sections.map(({ heading, anchor, text }) => [heading, anchor, text]),
  }));
}

export function search(index, query) {
  const words = plain(query).split(/\s+/).filter(Boolean);
  if (words.length === 0) return [];
  const best = new Map();
  for (const page of index) {
    const result = scorePage(page, words.map(startOfWord));
    if (result && !(best.get(page.guide)?.score >= result.score)) best.set(page.guide, { ...result, words });
  }
  return [...best.values()].sort((a, b) => b.score - a.score).slice(0, LIMIT);
}

function scorePage({ label, part, tasks, summary, address, sections }, patterns) {
  const named = patterns.map((pattern) => (count(label, pattern) ? 40 : 0) + (count(summary, pattern) ? 15 : 0));
  let best;
  let total = 0;
  for (const [heading, anchor, text] of sections) {
    const found = patterns.map((pattern) => scoreHeading(heading || label, pattern) + Math.min(count(text, pattern), 5));
    total += found.reduce((sum, value) => sum + value, 0);
    if (found.some((value, word) => value + named[word] === 0)) continue;
    const score = found.reduce((sum, value, word) => sum + value + named[word], 0);
    if (!best || score > best.score) best = { score, heading, anchor, text };
  }
  if (!best) return undefined;
  const score = best.score + Math.min(total / 2, 10) + (tasks ? 5 : 0);
  return { ...best, score, label, part, address: `${address}#${best.anchor}` };
}

function scoreHeading(heading, pattern) {
  const place = plain(heading).search(pattern);
  if (place === -1) return 0;
  return place === 0 ? 15 : 12;
}

export function snippet(text, words) {
  const pattern = new RegExp(words.map((word) => startOfWord(word).source).join("|"), "gu");
  const first = Math.max(0, plain(text).search(pattern));
  let start = Math.max(0, first - 40);
  if (start > 0) start = text.indexOf(" ", start) + 1;
  const rest = text.slice(start);
  const cut = rest.length > SNIPPET ? rest.slice(0, rest.lastIndexOf(" ", SNIPPET)) : rest;
  const parts = start > 0 ? [{ text: "… ", match: false }] : [];
  let end = 0;
  for (const match of plain(cut).matchAll(pattern)) {
    parts.push({ text: cut.slice(end, match.index), match: false });
    end = match.index + match[0].length;
    parts.push({ text: cut.slice(match.index, end), match: true });
  }
  parts.push({ text: cut.slice(end) + (cut === rest ? "" : " …"), match: false });
  return parts.filter((part) => part.text);
}

function plain(text) {
  // snippet() uses places in the result as places in the text, so the length must not change.
  return text.toLowerCase().replaceAll("_", "-");
}

function startOfWord(word) {
  return new RegExp(`(?<![\\p{L}\\p{N}])${word.replace(/[.*+?^${}()|[\]\\]/g, "\\$&")}`, "gu");
}

function count(text, pattern) {
  return plain(text).match(pattern)?.length ?? 0;
}
