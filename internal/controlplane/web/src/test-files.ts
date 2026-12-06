import { readFileSync } from "node:fs";
import { join } from "node:path";
import { pathToFileURL } from "node:url";

// TEMP: srcDir goes once no test reads a source file through it.
export const srcDir = pathToFileURL(`${import.meta.dirname}/`);

// The app's stylesheet, for tests that read what the CSS says. Vite hands an
// imported .css to the test as nothing, so it is read from disk. Sources are
// imported with ?raw, or import.meta.glob(..., { query: "?raw" }) for a folder.
export const appStyles = readFileSync(join(import.meta.dirname, "styles.css"), "utf8");
