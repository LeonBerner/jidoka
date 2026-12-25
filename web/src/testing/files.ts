import { readFileSync } from "node:fs";
import { join } from "node:path";

// Vite hands an imported .css to a test as nothing, so it is read from disk.
export const appStyles = readFileSync(join(import.meta.dirname, "../styles.css"), "utf8");

export function scanned(sources: Record<string, string>, ...expected: string[]): [path: string, source: string][] {
  const paths = Object.keys(sources);
  for (const want of expected) {
    const matched = want.endsWith("/") ? paths.some(path => path.startsWith(want)) : paths.includes(want);
    if (!matched) throw new Error(`the scan found nothing at ${want}; it found ${paths.length ? paths.join(", ") : "no files"}`);
  }
  if (!paths.length) throw new Error("the scan found no files");
  return Object.entries(sources);
}
