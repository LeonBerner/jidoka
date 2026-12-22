// Runs Hallmark's sloplint over the source of the site and every page of the built site. A Floor
// failure fails the check. A Reflex finding or a warning is only printed.
import { execFile } from "node:child_process";
import { existsSync, readdirSync } from "node:fs";
import { fileURLToPath } from "node:url";
import { promisify } from "node:util";
import { preview } from "astro";
import config from "../astro.config.js";

const root = fileURLToPath(new URL("..", import.meta.url));
const dist = fileURLToPath(new URL("../dist", import.meta.url));
const sloplint = fileURLToPath(new URL("../node_modules/hallmark/skills/hallmark/scripts/sloplint.mjs", import.meta.url));
// src/layouts is not here, because sloplint cannot see which styles a layout imports, and reports
// them as missing. It still checks the layout on every built page.
const sources = ["src/components", "src/pages", "src/styles"];

process.exitCode = await lint();

async function lint() {
  const pages = existsSync(dist) ? readdirSync(dist, { recursive: true }).filter((path) => path.endsWith(".html")) : [];
  if (pages.length === 0) {
    console.error("site/dist has no pages: run `npm run build` first");
    return 1;
  }

  const result = await run(pages);
  let report;
  try {
    report = JSON.parse(result.stdout);
  } catch {
    console.error(result.stdout, result.stderr);
    console.error("sloplint did not report JSON");
    return 1;
  }
  if (report.summary.render !== "ran") {
    console.error(`sloplint did not render the site (${report.summary.render}). It needs Chrome: set CHROME_PATH if it is not in the usual place`);
    return 1;
  }

  const failures = report.findings.filter(({ grade }) => grade === "FAIL");
  console.log(`sloplint: ${failures.length} Floor failures on ${pages.length} pages`);
  for (const { gate, grade, file, line, evidence, fix } of report.findings) {
    if (["FAIL", "REFLEX", "WARN"].includes(grade)) console.log(`  ${grade} gate ${gate} ${file}:${line} ${evidence}${fix ? ` | fix: ${fix}` : ""}`);
  }
  return failures.length ? 1 : 0;
}

async function run(pages) {
  const server = await preview({ root, logLevel: "error", server: { host: "127.0.0.1", port: 4175 } });
  try {
    const home = `http://127.0.0.1:${server.port}${config.base}/`;
    const urls = pages.flatMap((page) => ["--url", home + page.replace(/(^|\/)index\.html$/, "$1")]);
    const args = [sloplint, ...sources, "--genre", "modern-minimal", "--scope", "page", "--json", ...urls];
    // sloplint exits with 1 when it finds a failure, and its JSON is still the report.
    return await promisify(execFile)(process.execPath, args, { cwd: root, maxBuffer: 64 << 20 }).catch((failure) => failure);
  } finally {
    await server.stop();
  }
}
