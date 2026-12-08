import { readFileSync } from "node:fs";
import { join } from "node:path";
import { expect, test } from "vitest";

// BrandMark in components/ui/brand.tsx is the one drawing of the mark. A
// browser tab, the README and the design system page each need their own copy
// of it, and each copy must draw the same three shapes.

const root = join(import.meta.dirname, "../../../..");
const read = (path: string) => readFileSync(join(root, path), "utf8");

function shapes(source: string): string[] {
  return [...source.matchAll(/<path d="([^"]+)"|<circle cx="(\d+)" cy="(\d+)" r="(\d+)"/g)].map(([whole]) => whole);
}

const mark = shapes(read("internal/controlplane/web/src/components/ui/brand.tsx"));

test("BrandMark draws a rail, a cord and a handle", () => {
  expect(mark).toHaveLength(3);
});

test.each([
  "internal/controlplane/web/public/favicon.svg",
  ".github/assets/jidoka-mark-light.svg",
  ".github/assets/jidoka-mark-dark.svg",
  "docs/design-system/mark.html",
])("%s draws the same mark as BrandMark", (path) => {
  expect(shapes(read(path)).slice(0, 3)).toEqual(mark);
});
