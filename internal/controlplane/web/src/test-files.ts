import { readFileSync } from "node:fs";
import { join } from "node:path";

// The app's stylesheet, for tests that read what the CSS says. Vite hands an
// imported .css to the test as nothing, so it is read from disk. Sources are
// imported with ?raw, or import.meta.glob(..., { query: "?raw" }) for a folder.
export const appStyles = readFileSync(join(import.meta.dirname, "styles.css"), "utf8");

// scanned is the sources an import.meta.glob read, as [path, source] pairs, for
// a test that checks what the code says. A glob that matches nothing is not a
// pass, so each of expected must match at least one path. Give a folder as
// "./jobs/", a file as "./gen.tsx". A folder or file that was renamed or moved
// fails the test, naming it. Paths are relative to src, as import.meta.glob
// gives them in a file there.
export function scanned(sources: Record<string, string>, ...expected: string[]): [path: string, source: string][] {
  const paths = Object.keys(sources);
  for (const want of expected) {
    const matched = want.endsWith("/") ? paths.some(path => path.startsWith(want)) : paths.includes(want);
    if (!matched) throw new Error(`the scan found nothing at ${want}; it found ${paths.length ? paths.join(", ") : "no files"}`);
  }
  if (!paths.length) throw new Error("the scan found no files");
  return Object.entries(sources);
}
